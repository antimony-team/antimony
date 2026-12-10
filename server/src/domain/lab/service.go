package lab

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"github.com/charmbracelet/log"
	"github.com/samber/lo"
	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/auth"
	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment/clab/mgmt"
	"github.com/antimony-team/antimony/server/src/domain/statusmessage"
	"github.com/antimony-team/antimony/server/src/domain/topology"
	"github.com/antimony-team/antimony/server/src/domain/user"
	"github.com/antimony-team/antimony/server/src/socket"
	"github.com/antimony-team/antimony/server/src/storage"
	"github.com/antimony-team/antimony/server/src/utils"
)

const ShellTimeout = 60

type (
	RuntimeService interface {
		IsRunning(labId string) bool
		CanDelete(labId string) bool
		DestroyLab(lab *Lab) error

		// CreateNetlabTopology runs netlab create for a lab of a netlab topology and returns the containerlab topology
		// netlab generated, which the lab deploys.

		CreateNetlabTopology(
			ctx context.Context,
			lab *Lab,
			netlabTopologyFile string,
			labRunDirectory string,
			subnets mgmt.Subnets,
		) (string, error)
	}

	Service struct {
		config *config.AntimonyConfig

		repo            *Repository
		userRepo        *user.Repository
		topologyRepo    *topology.Repository
		topologyService *topology.Service
		storageManager  *storage.Manager

		runtimeService RuntimeService

		labEventBus *utils.EventBus[*Lab]

		statusMessageNamespace *socket.OutputNamespace[statusmessage.Message]

		// reservedMgmtSubnets are the management subnets of the labs that are being created, which aren't in the
		// database yet
		reservedMgmtSubnets []netip.Prefix
		mgmtMutex           sync.Mutex
	}
)

func CreateService(
	repo *Repository,
	userRepo *user.Repository,
	topologyRepo *topology.Repository,
	topologyService *topology.Service,
	storageManager *storage.Manager,
	config *config.AntimonyConfig,
	labEventBus *utils.EventBus[*Lab],
	statusMessageNamespace *socket.OutputNamespace[statusmessage.Message],
) *Service {
	labService := &Service{
		config:                 config,
		repo:                   repo,
		userRepo:               userRepo,
		topologyRepo:           topologyRepo,
		topologyService:        topologyService,
		storageManager:         storageManager,
		labEventBus:            labEventBus,
		runtimeService:         nil,
		statusMessageNamespace: statusMessageNamespace,
	}

	return labService
}

func (s *Service) Get(ctx context.Context, labFilter LabFilter, authUser auth.AuthenticatedUser) ([]Lab, error) {
	var (
		labs []Lab
		err  error
	)

	if !authUser.IsAdmin {
		if len(authUser.Collections) == 0 {
			return []Lab{}, nil
		}
		labFilter.MemberOf = authUser.Collections
	}

	if labs, err = s.repo.GetAll(ctx, &labFilter); err != nil {
		return nil, err
	}

	return labs, nil
}

func (s *Service) GetByUuid(ctx context.Context, labId string, authUser auth.AuthenticatedUser) (*Lab, error) {
	var (
		lab *Lab
		err error
	)
	if lab, err = s.repo.GetByUuid(ctx, labId); err != nil {
		return nil, err
	}

	// Deny request if user doesn't have access to the lab
	if !authUser.IsAdmin && !slices.Contains(authUser.Collections, lab.Collection.Name) {
		return nil, utils.ErrNoAccessToLab
	}

	return lab, err
}

func (s *Service) Create(ctx context.Context, req LabIn, authUser auth.AuthenticatedUser) (string, error) {
	labTopology, err := s.topologyRepo.GetByUuid(ctx, *req.TopologyId)
	if err != nil {
		return "", err
	}

	// Deny request if user does not have access to the lab topology's collection
	if !authUser.IsAdmin &&
		(!labTopology.Collection.PublicDeploy || !slices.Contains(authUser.Collections, labTopology.Collection.Name)) {
		return "", utils.ErrNoDeployAccessToCollection
	}

	creator, err := s.userRepo.GetByUuid(ctx, authUser.UserId)
	if err != nil {
		return "", utils.ErrUnauthorized
	}

	if err := utils.IsValidName(*req.Name); err != nil {
		return "", fmt.Errorf("%w: %s", utils.ErrInvalidLabName, err.Error())
	}

	if req.EndTime != nil && !req.EndTime.After(*req.StartTime) {
		return "", utils.ErrInvalidLabTime
	}

	// Lab names have to be unique per collection
	if _, err := s.repo.GetByCollectionAndName(ctx, labTopology.Collection.Name, *req.Name); err == nil {
		return "", utils.ErrLabNameExists
	} else if !errors.Is(err, utils.ErrLabNotFound) {
		return "", err
	}

	if labTopology.Type == topology.Types.Netlab && !s.config.Deployment.Netlab.Enabled {
		return "", fmt.Errorf("%w: netlab isn't enabled on this server", utils.ErrInvalidTopology)
	}

	topologyDefinitionString, topologyAnnotationsString, _, err := s.topologyService.LoadTopology(
		labTopology,
		[]topology.BindFile{},
	)
	if err != nil {
		log.Error(
			"Failed to read definition of topology at lab creation",
			"topology", labTopology.UUID,
			"error", err.Error(),
		)
		return "", utils.ErrAntimony
	}

	bindFiles, err := s.topologyRepo.GetBindFileForTopology(ctx, labTopology.UUID)
	if err != nil {
		log.Error(
			"Failed to get bind files for topology at lab creation",
			"topology", labTopology.UUID,
			"error", err.Error(),
		)
		return "", utils.ErrAntimony
	}

	bindFilePaths := lo.Map(bindFiles, func(bindFile topology.BindFile, index int) string {
		return bindFile.FilePath
	})

	findings, err := s.topologyService.Findings(labTopology, topologyDefinitionString, bindFilePaths)
	if err != nil {
		log.Error(
			"Failed to parse topology definition at lab creation",
			"topology", labTopology.UUID,
			"error", err.Error(),
		)

		return "", utils.ErrAntimony
	}

	// If the policy is enabled and the user is not an admin, the topology can't contain any unsafe features
	if s.config.Security.TopologyPolicy && !authUser.IsAdmin && len(findings) > 0 {
		return "", utils.ErrUnsafeTopology
	}

	labUuid := utils.GenerateUuid()
	lab := &Lab{
		UUID:                labUuid,
		Name:                *req.Name,
		StartTime:           *req.StartTime,
		EndTime:             req.EndTime,
		Creator:             *creator,
		Topology:            *labTopology,
		Collection:          labTopology.Collection,
		TopologyName:        labTopology.Name,
		TopologyType:        labTopology.Type,
		TopologyDefinition:  topologyDefinitionString,
		TopologyAnnotations: topologyAnnotationsString,
		InstanceName:        generateInstanceName(),
	}

	// The labs on Docker get management subnets of their own, clabernetes runs every lab in a namespace of its own
	var subnets mgmt.Subnets
	if s.config.Deployment.Provider != config.DeploymentProviders.Clabernetes {
		if subnets, err = s.reserveMgmtSubnets(ctx); err != nil {
			return "", err
		}
		defer s.releaseMgmtSubnets(subnets)
	}

	if err := s.createLabEnvironment(ctx, lab, subnets); err != nil {
		s.removeLabEnvironment(lab)

		if errors.Is(err, utils.ErrInvalidTopology) {
			return "", err
		}

		log.Error(
			"Failed to create lab environment",
			"topology", labTopology.UUID,
			"error", err.Error(),
		)

		return "", utils.ErrAntimony
	}

	if err := s.repo.Create(ctx, lab); err != nil {
		s.removeLabEnvironment(lab)
		return "", err
	}

	// Publish that a new lab has been created for the scheduler
	s.labEventBus.Publish("lab.created", lab)

	return labUuid, nil
}

func (s *Service) Update(ctx context.Context, req LabInPartial, labId string, authUser auth.AuthenticatedUser) error {
	lab, err := s.repo.GetByUuid(ctx, labId)
	if err != nil {
		return err
	}

	// Deny request if user is not the owner of the requested lab or an admin
	if !authUser.IsAdmin && authUser.UserId != lab.Creator.UUID {
		return utils.ErrNoWriteAccessToLab
	}

	// Don't allow modifications to running labs
	if s.runtimeService == nil || s.runtimeService.IsRunning(lab.UUID) {
		return utils.ErrLabRunning
	}

	if req.Name != nil {
		if err := utils.IsValidName(*req.Name); err != nil {
			return fmt.Errorf("%w: %s", utils.ErrInvalidLabName, err.Error())
		}

		// Lab names have to be unique per collection
		if existing, err := s.repo.GetByCollectionAndName(ctx, lab.Collection.Name, *req.Name); err == nil {
			if existing.UUID != lab.UUID {
				return utils.ErrLabNameExists
			}
		} else if !errors.Is(err, utils.ErrLabNotFound) {
			return err
		}

		lab.Name = *req.Name
	}

	timeChanged := false

	if req.Indefinite != nil && *req.Indefinite {
		lab.EndTime = nil
		timeChanged = true
	} else if req.EndTime != nil {
		lab.EndTime = req.EndTime
		timeChanged = true
	}

	if req.StartTime != nil {
		lab.StartTime = *req.StartTime
		timeChanged = true
	}

	if timeChanged && lab.EndTime != nil && !lab.EndTime.After(lab.StartTime) {
		return utils.ErrInvalidLabTime
	}

	if err := s.repo.Update(ctx, lab); err != nil {
		return err
	}

	if timeChanged {
		s.labEventBus.Publish("lab.moved", lab)
	}

	return nil
}

func (s *Service) Delete(ctx context.Context, labId string, authUser auth.AuthenticatedUser) error {
	lab, err := s.repo.GetByUuid(ctx, labId)
	if err != nil {
		return err
	}

	// Deny request if user is not the owner of the requested lab or an admin
	if !authUser.IsAdmin && authUser.UserId != lab.Creator.UUID {
		return utils.ErrNoWriteAccessToLab
	}

	return s.deleteLab(ctx, lab)
}

// DeleteLabsOfCollection deletes all labs of the collection with the given UUID. If any of them are running, it
// deletes none of them and returns utils.ErrLabRunning.
//
// It doesn't check permissions; the caller has already decided that the collection may be deleted.
func (s *Service) DeleteLabsOfCollection(ctx context.Context, collectionId string) error {
	labs, err := s.repo.GetByCollection(ctx, collectionId)
	if err != nil {
		return err
	}

	// Check all labs first, so a running lab doesn't leave the collection half deleted
	for i := range labs {
		if s.runtimeService == nil || !s.runtimeService.CanDelete(labs[i].UUID) {
			return fmt.Errorf("%w: lab %q is still running", utils.ErrLabRunning, labs[i].Name)
		}
	}

	for i := range labs {
		if err := s.deleteLab(ctx, &labs[i]); err != nil {
			return err
		}
	}

	return nil
}

func (s *Service) SetRuntimeService(runtimeService RuntimeService) {
	s.runtimeService = runtimeService
}

func (s *Service) deleteLab(ctx context.Context, lab *Lab) error {
	// Don't allow the deletion of running labs
	if s.runtimeService == nil || !s.runtimeService.CanDelete(lab.UUID) {
		return utils.ErrLabRunning
	}

	// A failed lab can still have containers, which can't be destroyed anymore once its run environment is removed
	if s.runtimeService.IsRunning(lab.UUID) {
		if err := s.runtimeService.DestroyLab(lab); err != nil {
			return err
		}
	}

	if err := s.storageManager.DeleteRunEnvironment(lab.UUID); err != nil {
		s.statusMessageNamespace.SendToAdmins(*statusmessage.Warning(
			"Lab Manager", fmt.Sprintf("Failed to remove run environment for %s: %s", lab.Name, err.Error()),
			"Failed to remove run environment", "lab", lab.UUID, "instance", lab.InstanceName, "topo", lab.Topology.Name,
		))

		return err
	}

	// Publish that a lab has been deleted for the scheduler
	s.labEventBus.Publish("lab.deleted", lab)

	return s.repo.Delete(ctx, lab)
}

// createLabEnvironment creates the lab's run directory with its copy of the topology, named after the lab's instance.
// The containerlab topology the lab deploys gets the lab's management network: Antimony writes it into a containerlab
// topology, and netlab create generates the one of a netlab topology with it. The lab keeps the subnets its containerlab
// topology uses.
func (s *Service) createLabEnvironment(ctx context.Context, lab *Lab, subnets mgmt.Subnets) error {
	var err error
	var labRunDirectory string
	var definitionString string

	hasMgmtSubnets := subnets.IPv4.IsValid()

	if labRunDirectory, err = s.storageManager.CreateLabEnvironment(lab.Topology.UUID, lab.UUID); err != nil {
		return err
	}

	if lab.TopologyType == topology.Types.Netlab {
		netlabTopologyFile := s.storageManager.GetLabTopologyDefinitionFile(
			lab.UUID,
			storage.NetlabTopologyFile,
		)

		if definitionString, err = s.runtimeService.CreateNetlabTopology(
			ctx,
			lab,
			netlabTopologyFile,
			labRunDirectory,
			subnets,
		); err != nil {
			return err
		}
	} else {
		if err = s.storageManager.ReadTopology(
			lab.Topology.UUID,
			storage.ClabTopologyFile,
			&definitionString,
			new(string),
		); err != nil {
			return err
		}

		// The containerlab backend requires renaming of the topology in the definition, since containerlab can't run
		// multiple labs with the same name. Netlab doesn't require this, as we pass the name to netlab create instead.
		if definitionString, err = s.renameTopology(
			definitionString,
			lab.InstanceName,
		); err != nil {
			return err
		}

		if hasMgmtSubnets {
			if definitionString, err = mgmt.Set(definitionString, lab.InstanceName, subnets); err != nil {
				return err
			}
		}

		if err = s.storageManager.WriteLabTopology(lab.UUID, storage.ClabTopologyFile, definitionString); err != nil {
			return err
		}
	}

	if hasMgmtSubnets {
		reserved, err := mgmt.Reserved(s.config.Deployment.Mgmt, subnets, definitionString)
		if err != nil {
			return err
		}

		lab.MgmtIPv4 = prefixString(reserved.IPv4)
		lab.MgmtIPv6 = prefixString(reserved.IPv6)
	}

	return nil
}

// removeLabEnvironment removes the run directory of a lab that couldn't be created.
func (s *Service) removeLabEnvironment(lab *Lab) {
	if err := s.storageManager.DeleteRunEnvironment(lab.UUID); err != nil {
		log.Warn(
			"Failed to remove run environment of lab that couldn't be created",
			"lab", lab.UUID,
			"error", err.Error(),
		)
	}
}

// reserveMgmtSubnets reserves the first free subnets of the pool of the labs' management networks for a lab that is
// being created, until releaseMgmtSubnets. Once the lab is in the database, its subnets are taken there.
func (s *Service) reserveMgmtSubnets(ctx context.Context) (mgmt.Subnets, error) {
	s.mgmtMutex.Lock()
	defer s.mgmtMutex.Unlock()

	taken, err := s.repo.GetMgmtSubnets(ctx)
	if err != nil {
		return mgmt.Subnets{}, err
	}

	subnets, err := mgmt.Free(s.config.Deployment.Mgmt, append(taken, s.reservedMgmtSubnets...))
	if err != nil {
		return mgmt.Subnets{}, err
	}

	s.reservedMgmtSubnets = append(s.reservedMgmtSubnets, subnets.IPv4, subnets.IPv6)
	return subnets, nil
}

func (s *Service) releaseMgmtSubnets(subnets mgmt.Subnets) {
	s.mgmtMutex.Lock()
	defer s.mgmtMutex.Unlock()

	s.reservedMgmtSubnets = slices.DeleteFunc(s.reservedMgmtSubnets, func(subnet netip.Prefix) bool {
		return subnet == subnets.IPv4 || subnet == subnets.IPv6
	})
}

// prefixString returns the subnet as the database keeps it, nil if there is none.
func prefixString(subnet netip.Prefix) *string {
	if !subnet.IsValid() {
		return nil
	}

	return new(subnet.String())
}

// renameTopology reads a topology and returns its new definition with the updated name.
// Only the value of the name changes,  everything else is written back as it was, including comments, anchors,
// the notation of links and the fields Antimony doesn't know.
func (s *Service) renameTopology(
	definitionString string,
	topologyName string,
) (string, error) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(definitionString), &document); err != nil {
		return "", err
	}

	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return "", utils.ErrInvalidTopology
	}

	// Other fields that are aliases of the name keep the old one
	if nameNode := utils.MappingValue(document.Content[0], "name"); nameNode != nil && nameNode.Anchor != "" {
		utils.DetachAliases(&document, nameNode)
		nameNode.Anchor = ""
	}

	utils.SetMappingValue(document.Content[0], "name", topologyName)

	return utils.EncodeYaml(&document)
}

// generateInstanceName returns a randomly generated name for a lab instance
func generateInstanceName() string {
	return "sb-" + strings.ReplaceAll(utils.GenerateUuid(), "-", "")[:12]
}
