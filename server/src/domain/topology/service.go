package topology

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	"github.com/samber/lo"

	"github.com/antimony-team/antimony/server/src/auth"
	"github.com/antimony-team/antimony/server/src/clabtypes"
	"github.com/antimony-team/antimony/server/src/config"
	netlabprovider "github.com/antimony-team/antimony/server/src/deployment/netlab"
	"github.com/antimony-team/antimony/server/src/domain/collection"
	"github.com/antimony-team/antimony/server/src/domain/schema"
	"github.com/antimony-team/antimony/server/src/domain/user"
	"github.com/antimony-team/antimony/server/src/policy"
	"github.com/antimony-team/antimony/server/src/storage"
	"github.com/antimony-team/antimony/server/src/utils"
)

type Service struct {
	repo           *Repository
	userRepo       *user.Repository
	collectionRepo *collection.Repository

	schemaService  *schema.Service
	storageManager *storage.Manager

	policyEngine *policy.Engine
	config       *config.AntimonyConfig

	// netlabProvider runs netlab create for the netlab topologies, nil if netlab isn't enabled.
	netlabProvider *netlabprovider.Provider

	// netlabGenerateLocks holds the getNetlabGenerateLock of each topology.
	netlabGenerateLocks      map[string]*netlabGenerateLock
	netlabGenerateLocksMutex sync.Mutex
}

// netlabGenerateLock is the lock of a topology's netlab output. Generating it holds the lock, reading it waits for a
// generation that is running.
type netlabGenerateLock struct {
	sync.RWMutex

	// inputHash is the hash of the files netlab generated the output from. It's empty until netlab generated the output
	// since the server started, so netlab always runs again after a restart.
	inputHash string
}

func CreateService(
	repo *Repository,
	userRepo *user.Repository,
	collectionRepo *collection.Repository,
	schemaService *schema.Service,
	storageManager *storage.Manager,
	policyEngine *policy.Engine,
	config *config.AntimonyConfig,
	netlabProvider *netlabprovider.Provider,
) *Service {
	return &Service{
		repo:           repo,
		userRepo:       userRepo,
		collectionRepo: collectionRepo,
		schemaService:  schemaService,
		storageManager: storageManager,
		policyEngine:   policyEngine,
		config:         config,
		netlabProvider: netlabProvider,

		netlabGenerateLocks: make(map[string]*netlabGenerateLock),
	}
}

func (s *Service) Get(ctx context.Context, authUser auth.AuthenticatedUser) ([]TopologyFull, error) {
	var (
		topologies []Topology
		err        error
	)

	if authUser.IsAdmin {
		topologies, err = s.repo.GetAll(ctx)
	} else {
		topologies, err = s.repo.GetFromCollections(ctx, authUser.Collections)
	}

	if err != nil {
		return nil, err
	}

	result := lo.FilterMap(topologies, func(topology Topology, index int) (TopologyFull, bool) {
		if topologyFull, err := s.createTopologyFull(ctx, &topology); err != nil {
			return TopologyFull{}, false
		} else {
			return *topologyFull, true
		}
	})

	return result, nil
}

func (s *Service) GetByUuid(
	ctx context.Context,
	labId string,
	authUser auth.AuthenticatedUser,
) (*TopologyFull, error) {
	var (
		topology *Topology
		err      error
	)
	if topology, err = s.repo.GetByUuid(ctx, labId); err != nil {
		return nil, err
	}

	// Deny request if user doesn't have access to the specified topology (Return generic not found error)
	if !authUser.IsAdmin && !slices.Contains(authUser.Collections, topology.Collection.Name) {
		return nil, utils.ErrUuidNotFound
	}

	return s.createTopologyFull(ctx, topology)
}

func (s *Service) Create(ctx context.Context, req TopologyIn, authUser auth.AuthenticatedUser) (string, error) {
	topologyCollection, err := s.collectionRepo.GetByUuid(ctx, *req.CollectionId)
	if err != nil {
		return "", err
	}

	// Deny request if user does not have access to the target collection
	if !authUser.IsAdmin &&
		(!topologyCollection.PublicWrite || !slices.Contains(authUser.Collections, topologyCollection.Name)) {
		return "", utils.ErrNoWriteAccessToCollection
	}

	if req.Type == Types.Netlab && !s.config.Deployment.Netlab.Enabled {
		return "", utils.ErrNetlabDisabled
	}

	name, err := s.getTopologyName(req.Type, *req.Definition)
	if err != nil {
		return "", err
	}

	if _, err := s.schemaService.ParseAnnotations(*req.Annotations); err != nil {
		return "", err
	}

	// Don't allow duplicate topology names within the same collection
	if topologies, err := s.repo.GetByName(ctx, name, *req.CollectionId); err != nil {
		return "", err
	} else if len(topologies) > 0 {
		return "", utils.ErrTopologyNameExists
	}

	creatorUser, err := s.userRepo.GetByUuid(ctx, authUser.UserId)
	if err != nil {
		return "", utils.ErrUnauthorized
	}

	// The files are written before the row, so they're deleted again if the topology can't be created
	newUuid := utils.GenerateUuid()
	if err := s.saveTopology(newUuid, req.Type, req.Definition, req.Annotations); err != nil {
		s.deleteTopologyFiles(newUuid)
		return "", err
	}

	err = s.repo.Create(ctx, &Topology{
		UUID:             newUuid,
		Name:             name,
		Type:             req.Type,
		SyncUrl:          *req.SyncUrl,
		Collection:       *topologyCollection,
		Creator:          *creatorUser,
		LastDeployFailed: false,
	})
	if err != nil {
		s.deleteTopologyFiles(newUuid)
		return "", err
	}

	return newUuid, nil
}

func (s *Service) Update(
	ctx context.Context,
	req TopologyInPartial,
	topologyId string,
	authUser auth.AuthenticatedUser,
) error {
	topology, err := s.repo.GetByUuid(ctx, topologyId)
	if err != nil {
		return err
	}

	// Deny request if user is not the owner of the requested topology or an admin
	if !authUser.IsAdmin && authUser.UserId != topology.Creator.UUID {
		return utils.ErrNoWriteAccessToTopology
	}

	// Deny request if user does not have access to topology's collection
	if !authUser.IsAdmin &&
		(!topology.Collection.PublicWrite || !slices.Contains(authUser.Collections, topology.Collection.Name)) {
		return utils.ErrNoWriteAccessToCollection
	}

	topologyCollection := topology.Collection
	topologyName := topology.Name

	if req.CollectionId != nil {
		newCollection, err := s.collectionRepo.GetByUuid(ctx, *req.CollectionId)
		if err != nil {
			return err
		}

		// Deny change of a collection if the user does not have access to the new collection
		if !authUser.IsAdmin &&
			(!newCollection.PublicWrite || !slices.Contains(authUser.Collections, newCollection.Name)) {
			return utils.ErrNoWriteAccessToCollection
		}

		topologyCollection = *newCollection
	}

	if req.Definition != nil {
		if topologyName, err = s.getTopologyName(topology.Type, *req.Definition); err != nil {
			return err
		}
	}

	if req.Annotations != nil {
		if _, err := s.schemaService.ParseAnnotations(*req.Annotations); err != nil {
			return err
		}
	}

	// Don't allow duplicate topology names within the same collection
	if topologyName != topology.Name || topologyCollection.ID != topology.Collection.ID {
		if topologies, err := s.repo.GetByName(ctx, topologyName, topologyCollection.UUID); err != nil {
			return err
		} else if len(topologies) > 0 {
			return utils.ErrTopologyNameExists
		}
	}

	if req.Definition != nil || req.Annotations != nil {
		if err := s.saveTopology(topology.UUID, topology.Type, req.Definition, req.Annotations); err != nil {
			return err
		}
	}

	topology.Name = topologyName
	topology.Collection = topologyCollection

	if req.SyncUrl != nil {
		topology.SyncUrl = *req.SyncUrl
	}

	return s.repo.Update(ctx, topology)
}

func (s *Service) Delete(ctx context.Context, topologyId string, authUser auth.AuthenticatedUser) error {
	topology, err := s.repo.GetByUuid(ctx, topologyId)
	if err != nil {
		return err
	}

	// Deny request if user is not the owner of the requested topology or an admin
	if !authUser.IsAdmin && authUser.UserId != topology.Creator.UUID {
		return utils.ErrNoWriteAccessToTopology
	}

	// Deny request if user does not have access to topology's collection
	if !authUser.IsAdmin &&
		(!topology.Collection.PublicWrite || !slices.Contains(authUser.Collections, topology.Collection.Name)) {
		return utils.ErrNoWriteAccessToCollection
	}

	if err := s.repo.Delete(ctx, topology); err != nil {
		return err
	}

	s.policyEngine.Forget(topology.UUID)
	s.deleteTopologyFiles(topology.UUID)
	return nil
}

// DeleteTopologiesOfCollection deletes all topologies of the collection with the given UUID.
//
// It doesn't check permissions; the caller has already decided that the collection may be deleted.
func (s *Service) DeleteTopologiesOfCollection(ctx context.Context, collectionId string) error {
	topologyIds, err := s.repo.DeleteByCollection(ctx, collectionId)
	if err != nil {
		return err
	}

	// Make sure the policy engine forgets the topologies, and delete their files
	for i := range topologyIds {
		s.policyEngine.Forget(topologyIds[i])
		s.deleteTopologyFiles(topologyIds[i])
	}

	return nil
}

func (s *Service) CreateBindFile(
	ctx context.Context,
	topologyId string,
	req BindFileIn,
	authUser auth.AuthenticatedUser,
) (string, error) {
	bindFileTopology, err := s.repo.GetByUuid(ctx, topologyId)
	if err != nil {
		return "", err
	}

	// Deny request if user does not have access to the owning topology
	if !authUser.IsAdmin && bindFileTopology.Creator.UUID != authUser.UserId {
		return "", utils.ErrNoWriteAccessToBindFile
	}

	// Deny request if user does not have access to topology's collection
	if !authUser.IsAdmin &&
		(!bindFileTopology.Collection.PublicWrite || !slices.Contains(authUser.Collections, bindFileTopology.Collection.Name)) {
		return "", utils.ErrNoWriteAccessToCollection
	}

	// Validate and canonicalize the client-supplied path before anything else
	filePath, err := storage.ValidateBindFilePath(*req.FilePath)
	if err != nil {
		return "", err
	}

	// Don't allow duplicate bind file names within the same topology
	if nameExists, err := s.repo.DoesBindFilePathExist(
		ctx,
		filePath,
		bindFileTopology.UUID,
		"",
	); err != nil {
		return "", err
	} else if nameExists {
		return "", utils.ErrBindFileExists
	}

	if err := s.saveBindFile(topologyId, filePath, *req.Content); err != nil {
		return "", err
	}

	newUuid := utils.GenerateUuid()
	err = s.repo.CreateBindFile(ctx, &BindFile{
		UUID:     newUuid,
		FilePath: filePath,
		Topology: *bindFileTopology,
	})

	return newUuid, err
}

func (s *Service) UpdateBindFile(
	ctx context.Context,
	req BindFileInPartial,
	topologyId string,
	bindFileId string,
	authUser auth.AuthenticatedUser,
) error {
	bindFile, err := s.repo.GetBindFileByUuid(ctx, bindFileId)
	if err != nil {
		return err
	}

	if bindFile.Topology.UUID != topologyId {
		return utils.ErrUuidNotFound
	}

	bindFileTopology, err := s.repo.GetByUuid(ctx, bindFile.Topology.UUID)
	if err != nil {
		return err
	}

	// Deny request if user does not have access to the owning topology
	if !authUser.IsAdmin && authUser.UserId != bindFileTopology.Creator.UUID {
		return utils.ErrNoWriteAccessToBindFile
	}

	// Deny request if user does not have access to topology's collection
	if !authUser.IsAdmin &&
		(!bindFileTopology.Collection.PublicWrite || !slices.Contains(authUser.Collections, bindFileTopology.Collection.Name)) {
		return utils.ErrNoWriteAccessToCollection
	}

	bindFilePath := bindFile.FilePath

	if req.FilePath != nil {
		// Validate and canonicalize the client-supplied path before anything else
		newPath, err := storage.ValidateBindFilePath(*req.FilePath)
		if err != nil {
			return err
		}

		// Don't allow duplicate bind file names within the same topology
		if nameExists, err := s.repo.DoesBindFilePathExist(
			ctx,
			newPath,
			bindFileTopology.UUID,
			bindFileId,
		); err != nil {
			return err
		} else if nameExists {
			return utils.ErrBindFileExists
		}

		bindFilePath = newPath
	}

	var bindFileContent string
	if req.Content != nil {
		bindFileContent = *req.Content
	} else {
		bindFileOut, err := s.loadBindFile(bindFileTopology.UUID, *bindFile)
		if err != nil {
			return err
		}

		bindFileContent = bindFileOut.Content
	}

	// Only now that the content is in hand is it safe to drop the file at the old path.
	if bindFile.FilePath != bindFilePath {
		if err := s.removeBindFile(bindFileTopology.UUID, bindFile.FilePath); err != nil {
			log.Errorf("Failed to delete old bind file '%s': %s", bindFile.FilePath, err.Error())
		}
	}

	if err := s.saveBindFile(bindFileTopology.UUID, bindFilePath, bindFileContent); err != nil {
		return err
	}

	bindFile.FilePath = bindFilePath

	return s.repo.UpdateBindFile(ctx, bindFile)
}

func (s *Service) DeleteBindFile(
	ctx context.Context,
	topologyId string,
	bindFileId string,
	authUser auth.AuthenticatedUser,
) error {
	bindFile, err := s.repo.GetBindFileByUuid(ctx, bindFileId)
	if err != nil {
		return err
	}

	if bindFile.Topology.UUID != topologyId {
		return utils.ErrUuidNotFound
	}

	bindFileTopology, err := s.repo.GetByUuid(ctx, bindFile.Topology.UUID)
	if err != nil {
		return err
	}

	// Deny request if user does not have access to the owning topology
	if !authUser.IsAdmin && authUser.UserId != bindFileTopology.Creator.UUID {
		return utils.ErrNoWriteAccessToBindFile
	}

	// Deny request if user does not have access to topology's collection
	if !authUser.IsAdmin &&
		(!bindFileTopology.Collection.PublicWrite || !slices.Contains(authUser.Collections, bindFileTopology.Collection.Name)) {
		return utils.ErrNoWriteAccessToCollection
	}

	if err := s.removeBindFile(bindFileTopology.UUID, bindFile.FilePath); err != nil {
		log.Errorf("Failed to delete bind file '%s': %s", bindFile.FilePath, err.Error())
	}

	return s.repo.DeleteBindFile(ctx, bindFile)
}

// GetNetlabOutput returns the output netlab last generated for a netlab topology, and false if it hasn't generated any.
func (s *Service) GetNetlabOutput(
	ctx context.Context,
	topologyId string,
	authUser auth.AuthenticatedUser,
) (*NetlabGenerateOut, bool, error) {
	topology, err := s.repo.GetByUuid(ctx, topologyId)
	if err != nil {
		return nil, false, err
	}

	// Deny request if user doesn't have access to the specified topology (Return generic not found error)
	if !authUser.IsAdmin && !slices.Contains(authUser.Collections, topology.Collection.Name) {
		return nil, false, utils.ErrUuidNotFound
	}

	if topology.Type != Types.Netlab {
		return nil, false, utils.ErrNotNetlabTopology
	}

	if !s.config.Deployment.Netlab.Enabled {
		return nil, false, utils.ErrNetlabDisabled
	}

	// We have to make sure only thread reads / writes the netlab topology at once
	lock := s.getNetlabGenerateLock(topology.UUID)
	lock.RLock()
	defer lock.RUnlock()

	output, err := s.getNetlabOutput(topology.UUID)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		log.Errorf("Failed to read netlab output for %s: %s", topology.UUID, err.Error())
		return nil, false, utils.ErrFileStorage
	}

	return output, true, nil
}

// GenerateNetlabOutput runs netlab create on the saved definition of a netlab topology, and returns its output.
func (s *Service) GenerateNetlabOutput(
	ctx context.Context,
	topologyId string,
	authUser auth.AuthenticatedUser,
) (*NetlabGenerateOut, error) {
	topology, err := s.getNetlabTopologyToWrite(ctx, topologyId, authUser)
	if err != nil {
		return nil, err
	}

	// We have to make sure only thread reads / writes the netlab topology at once
	lock := s.getNetlabGenerateLock(topology.UUID)
	lock.Lock()
	defer lock.Unlock()

	// Hashed before anything else is read, so a change while netlab runs makes it run again the next time
	inputHash, err := s.storageManager.HashNetlabInput(topology.UUID)
	if err != nil {
		log.Errorf("Failed to hash the netlab input of %s: %s", topology.UUID, err.Error())
		return nil, utils.ErrFileStorage
	}

	var definition string
	if err := s.storageManager.ReadTopologyFile(topology.UUID, storage.NetlabTopologyFile, &definition); err != nil {
		log.Errorf("Failed to read netlab topology for %s: %s", topology.UUID, err.Error())
		return nil, utils.ErrFileStorage
	}

	// The findings of a netlab topology don't depend on its files
	findings, err := s.Findings(topology, definition, nil)
	if err != nil {
		return nil, err
	}

	// If the policy is enabled and the user is not an admin, the topology can't contain any unsafe features
	if s.config.Security.TopologyPolicy && !authUser.IsAdmin && len(findings) > 0 {
		return nil, utils.ErrUnsafeTopology
	}

	// netlab only runs again once its input changed. The kept definition is compared too, since it can have changed while
	// netlab ran and been changed back since.
	if lock.inputHash == inputHash {
		if output, err := s.getNetlabOutput(topology.UUID); err == nil && output.OriginalDefinition == definition {
			return output, nil
		}
	}

	// A run that fails can leave the output half written
	lock.inputHash = ""

	directory, err := s.storageManager.CreateNetlabOutputDirectory(topology.UUID)
	if err != nil {
		log.Errorf("Failed to create netlab output directory for %s: %s", topology.UUID, err.Error())
		return nil, utils.ErrFileStorage
	}

	// We execute netlab create in its output directory but use the original topology file outside of that directory
	err = s.netlabProvider.Create(ctx, filepath.Join("..", storage.NetlabTopologyFile), directory, nil)
	if errors.Is(err, utils.ErrInvalidTopology) {
		return nil, err
	} else if err != nil {
		log.Errorf("Failed to run netlab create for %s: %s", topology.UUID, err.Error())
		return nil, utils.ErrAntimony
	}

	// The definition only goes next to the output once netlab generated it, so a failed run keeps the last output
	netlabOutputFile := filepath.Join(storage.NetlabTopologyOutputDirectory, storage.NetlabTopologyFile)
	err = s.storageManager.WriteTopologyFile(topology.UUID, netlabOutputFile, definition)
	if err != nil {
		log.Errorf("Failed to write netlab output for %s: %s", topology.UUID, err.Error())
		return nil, utils.ErrFileStorage
	}

	lock.inputHash = inputHash

	output, err := s.getNetlabOutput(topology.UUID)
	if err != nil {
		log.Errorf("Failed to read netlab output for %s: %s", topology.UUID, err.Error())
		return nil, utils.ErrFileStorage
	}

	return output, nil
}

// DeleteOrphanedFiles deletes the directories in storage that don't belong to a topology.
// Only directories named like a topology's ID are deleted, so a storage path that has other directories
// in it keeps them.
func (s *Service) DeleteOrphanedFiles(ctx context.Context) {
	topologies, err := s.repo.GetAll(ctx)
	if err != nil {
		return
	}

	directories, err := s.storageManager.GetTopologyDirectories()
	if err != nil {
		log.Errorf("Failed to list the topology directories in storage: %s", err.Error())
		return
	}

	topologyIds := make(map[string]bool, len(topologies))
	for _, topology := range topologies {
		topologyIds[topology.UUID] = true
	}

	for _, directory := range directories {
		if topologyIds[directory] || !utils.IsUuid(directory) {
			continue
		}

		log.Info("Topology files without a topology found. Deleting.", "dir", directory)
		s.deleteTopologyFiles(directory)
	}
}

func (s *Service) saveTopology(topologyId string, topologyType Type, definition *string, annotations *string) error {
	definitionFile := topologyType.DefinitionFileName()
	if err := s.storageManager.WriteTopology(topologyId, definitionFile, definition, annotations); err != nil {
		log.Errorf("Failed to write topology definition for %s: %s", topologyId, err.Error())
		return err
	}

	return nil
}

// deleteTopologyFiles deletes the directory of a topology. A failure only leaves its files behind, so it's logged.
func (s *Service) deleteTopologyFiles(topologyId string) {
	// We have to make sure only thread reads / writes the netlab topology at once
	lock := s.getNetlabGenerateLock(topologyId)
	lock.Lock()
	defer lock.Unlock()
	defer s.deleteNetlabGenerateLock(topologyId)

	if err := s.storageManager.DeleteTopology(topologyId); err != nil {
		log.Errorf("Failed to delete the files of topology %s: %s", topologyId, err.Error())
	}
}

func (s *Service) ReadTopologyFiles(topology *Topology, bindFiles []BindFile) (string, string, []BindFileFull, error) {
	var definition string
	var annotations string

	err := s.storageManager.ReadTopology(topology.UUID, topology.Type.DefinitionFileName(), &definition, &annotations)
	if err != nil {
		log.Errorf("Failed to read topology for %s: %s", topology.UUID, err.Error())
		return "", "", nil, err
	}

	bindFilesFull := make([]BindFileFull, 0)
	for _, bindFile := range bindFiles {
		bindFileOut, err := s.loadBindFile(topology.UUID, bindFile)
		if err != nil {
			return "", "", nil, err
		}

		bindFilesFull = append(bindFilesFull, *bindFileOut)
	}

	return definition, annotations, bindFilesFull, nil
}

func (s *Service) SetLastDeployFailed(ctx context.Context, topology *Topology, hasFailed bool) {
	topology.LastDeployFailed = hasFailed
	err := s.repo.Update(ctx, topology)

	if err != nil {
		log.Error("Failed to set last deployment failed on topology", "topo", topology.UUID)
	}
}

// Findings returns the unsafe features of a topology's definition. netlab runs code from the topology on the server, so
// a netlab topology is always unsafe.
func (s *Service) Findings(topology *Topology, definition string, bindFilePaths []string) ([]policy.Finding, error) {
	if topology.Type == Types.Netlab {
		if _, err := s.schemaService.GetNetlabTopologyName(definition); err != nil {
			return nil, err
		}

		return policy.NetlabFindings(), nil
	}

	var (
		clabDefinition clabtypes.TopologyDefinition
		definitionRaw  any
	)
	if err := s.schemaService.ParseClabTopology(definition, &clabDefinition, &definitionRaw); err != nil {
		return nil, err
	}

	return s.policyEngine.Check(topology.UUID, definitionRaw, clabDefinition.Topology, definition, bindFilePaths), nil
}

// getTopologyName checks a topology definition of the type and returns the topology's name.
func (s *Service) getTopologyName(topologyType Type, definition string) (string, error) {
	if topologyType == Types.Netlab {
		return s.schemaService.GetNetlabTopologyName(definition)
	}

	var clabDefinition clabtypes.TopologyDefinition
	if err := s.schemaService.ParseClabTopology(definition, &clabDefinition, new(any)); err != nil {
		return "", err
	}

	return clabDefinition.Name, nil
}

func (s *Service) createTopologyFull(ctx context.Context, topology *Topology) (*TopologyFull, error) {
	var (
		definitionString string
		annotations      string
		bindFilesFull    []BindFileFull
	)

	bindFiles, err := s.repo.GetBindFilesForTopology(ctx, topology.UUID)
	if err != nil {
		log.Errorf("Failed to get bind files for topology '%s': %s", topology.UUID, err.Error())
		return nil, utils.ErrInvalidTopology
	}

	if definitionString, annotations, bindFilesFull, err = s.ReadTopologyFiles(topology, bindFiles); err != nil {
		log.Errorf("Failed to read definition of topology '%s': %s", topology.UUID, err.Error())
		return nil, utils.ErrInvalidTopology
	}

	bindFilePaths := lo.Map(bindFiles, func(bindFile BindFile, _ int) string {
		return bindFile.FilePath
	})

	findings, err := s.Findings(topology, definitionString, bindFilePaths)
	if err != nil {
		return nil, err
	}

	return &TopologyFull{
		ID:               topology.UUID,
		Type:             topology.Type,
		Definition:       definitionString,
		Annotations:      annotations,
		SyncUrl:          topology.SyncUrl,
		Collection:       topology.Collection,
		Creator:          topology.Creator,
		BindFiles:        bindFilesFull,
		LastDeployFailed: topology.LastDeployFailed,
		PolicyFindings:   findings,
	}, nil
}

// DeleteNetlabOutput deletes what netlab generated for a netlab topology, so netlab runs again the next time. Labs keep
// theirs, they have their own.
func (s *Service) DeleteNetlabOutput(ctx context.Context, topologyId string, authUser auth.AuthenticatedUser) error {
	topology, err := s.getNetlabTopologyToWrite(ctx, topologyId, authUser)
	if err != nil {
		return err
	}

	lock := s.getNetlabGenerateLock(topology.UUID)
	lock.Lock()
	defer lock.Unlock()

	lock.inputHash = ""
	if err := s.storageManager.DeleteNetlabOutput(topology.UUID); err != nil {
		log.Errorf("Failed to delete netlab output of %s: %s", topology.UUID, err.Error())
		return utils.ErrFileStorage
	}

	return nil
}

// getNetlabTopologyToWrite returns a netlab topology whose output the user may generate or delete, if netlab is enabled
func (s *Service) getNetlabTopologyToWrite(
	ctx context.Context,
	topologyId string,
	authUser auth.AuthenticatedUser,
) (*Topology, error) {
	topology, err := s.repo.GetByUuid(ctx, topologyId)
	if err != nil {
		return nil, err
	}

	// Deny request if user is not the owner of the requested topology or an admin
	if !authUser.IsAdmin && authUser.UserId != topology.Creator.UUID {
		return nil, utils.ErrNoWriteAccessToTopology
	}

	// Deny request if user does not have access to topology's collection
	if !authUser.IsAdmin &&
		(!topology.Collection.PublicWrite || !slices.Contains(authUser.Collections, topology.Collection.Name)) {
		return nil, utils.ErrNoWriteAccessToCollection
	}

	if topology.Type != Types.Netlab {
		return nil, utils.ErrNotNetlabTopology
	}

	if !s.config.Deployment.Netlab.Enabled {
		return nil, utils.ErrNetlabDisabled
	}

	return topology, nil
}

func (s *Service) getNetlabGenerateLock(topologyId string) *netlabGenerateLock {
	s.netlabGenerateLocksMutex.Lock()
	defer s.netlabGenerateLocksMutex.Unlock()

	lock, exists := s.netlabGenerateLocks[topologyId]
	if !exists {
		lock = &netlabGenerateLock{}
		s.netlabGenerateLocks[topologyId] = lock
	}

	return lock
}

func (s *Service) deleteNetlabGenerateLock(topologyId string) {
	s.netlabGenerateLocksMutex.Lock()
	defer s.netlabGenerateLocksMutex.Unlock()

	delete(s.netlabGenerateLocks, topologyId)
}

// getNetlabOutput reads what netlab last generated for a topology. The error is fs.ErrNotExist if netlab hasn't
// generated anything for it yet.
func (s *Service) getNetlabOutput(topologyId string) (*NetlabGenerateOut, error) {
	var originalDefinition, generatedClabTopology, generatedNetlabJson string
	var generatedAt time.Time
	if err := s.storageManager.ReadNetlabOutput(
		topologyId,
		&originalDefinition,
		&generatedClabTopology,
		&generatedNetlabJson,
		&generatedAt,
	); err != nil {
		return nil, err
	}

	generatedNetlabTopology, err := netlabprovider.StripInput([]byte(generatedNetlabJson))
	if err != nil {
		return nil, err
	}

	return &NetlabGenerateOut{
		OriginalDefinition:      originalDefinition,
		GeneratedClabTopology:   generatedClabTopology,
		GeneratedNetlabTopology: generatedNetlabTopology,
		GeneratedAt:             generatedAt,
	}, nil
}

func (s *Service) loadBindFile(topologyId string, bindFile BindFile) (*BindFileFull, error) {
	var fileContent string
	if err := s.storageManager.ReadBindFile(topologyId, bindFile.FilePath, &fileContent); err != nil {
		log.Errorf("Failed to read bind file '%s' for '%s': %s", bindFile.FilePath, topologyId, err.Error())
		return nil, err
	}

	bindFileFull := &BindFileFull{
		ID:       bindFile.UUID,
		FilePath: bindFile.FilePath,
		Content:  fileContent,
		Topology: bindFile.Topology,
	}

	return bindFileFull, nil
}

func (s *Service) removeBindFile(topologyId string, filePath string) error {
	if err := s.storageManager.DeleteBindFile(topologyId, filePath); err != nil {
		log.Errorf("Failed to delete bind file '%s' for '%s': %s", filePath, topologyId, err.Error())
		return err
	}

	return nil
}

func (s *Service) saveBindFile(topologyId string, filePath string, fileContent string) error {
	if err := s.storageManager.WriteBindFile(topologyId, filePath, fileContent); err != nil {
		log.Errorf("Failed to write bind file '%s' for '%s': %s", filePath, topologyId, err.Error())
		return err
	}

	return nil
}
