package topology

import (
	"context"
	"fmt"
	"slices"

	"github.com/charmbracelet/log"
	"github.com/samber/lo"

	"github.com/antimony-team/antimony/server/src/auth"
	"github.com/antimony-team/antimony/server/src/clabtypes"
	"github.com/antimony-team/antimony/server/src/config"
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
}

func CreateService(
	repo *Repository,
	userRepo *user.Repository,
	collectionRepo *collection.Repository,
	schemaService *schema.Service,
	storageManager *storage.Manager,
	policyEngine *policy.Engine,
	config *config.AntimonyConfig,
) *Service {
	return &Service{
		repo:           repo,
		userRepo:       userRepo,
		collectionRepo: collectionRepo,
		schemaService:  schemaService,
		storageManager: storageManager,
		policyEngine:   policyEngine,
		config:         config,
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

	topologyType := Types.Containerlab
	if req.Type != nil {
		topologyType = *req.Type
	}

	if topologyType == Types.Netlab && !s.config.Deployment.Netlab.Enabled {
		return "", fmt.Errorf("%w: netlab isn't enabled on this server", utils.ErrInvalidTopology)
	}

	name, err := s.parseDefinition(topologyType, *req.Definition)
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
	if err := s.saveTopology(newUuid, topologyType, req.Definition, req.Annotations); err != nil {
		s.deleteTopologyFiles(newUuid)
		return "", err
	}

	err = s.repo.Create(ctx, &Topology{
		UUID:             newUuid,
		Name:             name,
		Type:             topologyType,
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
		if topologyName, err = s.parseDefinition(topology.Type, *req.Definition); err != nil {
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

// DeleteOrphanedFiles deletes the directories in storage that don't belong to a topology, such as the ones of topologies
// deleted from the database directly. Only directories named like a topology's ID are deleted, so a storage path that
// has other directories in it keeps them.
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
	if err := s.storageManager.DeleteTopology(topologyId); err != nil {
		log.Errorf("Failed to delete the files of topology %s: %s", topologyId, err.Error())
	}
}

func (s *Service) LoadTopology(topology *Topology, bindFiles []BindFile) (string, string, []BindFileFull, error) {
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

// parseDefinition checks a topology definition of the type and returns the topology's name.
func (s *Service) parseDefinition(topologyType Type, definition string) (string, error) {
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

	bindFiles, err := s.repo.GetBindFileForTopology(ctx, topology.UUID)
	if err != nil {
		log.Errorf("Failed to get bind files for topology '%s': %s", topology.UUID, err.Error())
		return nil, utils.ErrInvalidTopology
	}

	if definitionString, annotations, bindFilesFull, err = s.LoadTopology(topology, bindFiles); err != nil {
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
