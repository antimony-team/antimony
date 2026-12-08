package instance

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	"github.com/samber/lo"
	clab "github.com/srl-labs/containerlab/types"
	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/auth"
	"github.com/antimony-team/antimony/server/src/clabtypes"
	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/deployment/netlab"
	"github.com/antimony-team/antimony/server/src/domain/lab"
	"github.com/antimony-team/antimony/server/src/domain/schema"
	"github.com/antimony-team/antimony/server/src/domain/statusmessage"
	"github.com/antimony-team/antimony/server/src/domain/topology"
	"github.com/antimony-team/antimony/server/src/socket"
	"github.com/antimony-team/antimony/server/src/storage"
	"github.com/antimony-team/antimony/server/src/utils"
)

type Service struct {
	config *config.AntimonyConfig

	// Map of currently active instances indexed by lab ID.
	// The instances can be in any of the real states.
	instances      map[string]*Instance
	instancesMutex sync.Mutex

	nodeKindConfigs map[string]NodeKindConfig

	monitor *Monitor

	labRepo         *lab.Repository
	schemaService   *schema.Service
	topologyService *topology.Service

	storageManager *storage.Manager
	socketManager  *socket.Manager

	deploymentProvider deployment.Provider
	// netlabProvider deploys and destroys the netlab labs with the deployment provider, nil if netlab isn't enabled
	netlabProvider *netlab.Provider

	labEventBus *utils.EventBus[*lab.Lab]

	updatesNamespace       *socket.OutputNamespace[instanceUpdate]
	statusMessageNamespace *socket.OutputNamespace[statusmessage.Message]

	// ctx governs the lifetime of the service's background workers. It is canceled by Close.
	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
}

func CreateService(
	config *config.AntimonyConfig,
	schemaService *schema.Service,
	labRepo *lab.Repository,
	topologyService *topology.Service,
	storageManager *storage.Manager,
	socketManager *socket.Manager,
	labEventBus *utils.EventBus[*lab.Lab],
	statusMessageNamespace *socket.OutputNamespace[statusmessage.Message],
	deploymentProvider deployment.Provider,
	netlabProvider *netlab.Provider,
) *Service {
	monitor := CreateMonitor(socketManager, deploymentProvider)

	ctx, cancel := context.WithCancel(context.Background())

	service := &Service{
		config:                 config,
		labRepo:                labRepo,
		schemaService:          schemaService,
		topologyService:        topologyService,
		monitor:                monitor,
		nodeKindConfigs:        getNodeKindConfigs(config.Containerlab.KindsConfig),
		instances:              make(map[string]*Instance),
		instancesMutex:         sync.Mutex{},
		storageManager:         storageManager,
		labEventBus:            labEventBus,
		deploymentProvider:     deploymentProvider,
		netlabProvider:         netlabProvider,
		socketManager:          socketManager,
		statusMessageNamespace: statusMessageNamespace,
		ctx:                    ctx,
		cancel:                 cancel,
		closeOnce:              sync.Once{},
	}

	service.updatesNamespace = socket.CreateOutputNamespace[instanceUpdate](
		socketManager, false, nil, false, nil, "lab-updates",
	)

	go service.registerProviderEventListener(ctx)

	go service.monitor.Run(ctx)

	return service
}

// Revive restores instances from the labs in the database and the containers the deployment provider reports and must
// be called once during startup.
func (s *Service) Revive() {
	s.reviveInstances()

	s.updatesNamespace.Send(instanceUpdate{
		LabId: nil,
	})
}

// Close stops the service's background workers, cancels any in-flight deployments, and releases the socket namespaces
// owned by the service and its instances. It is safe to call more than once.
func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.cancel()
		s.monitor.Close()

		s.instancesMutex.Lock()
		for labId, instance := range s.instances {
			instance.DeploymentMutex.Lock()
			if instance.DeploymentCancel != nil {
				instance.DeploymentCancel()
			}
			instance.DeploymentMutex.Unlock()

			if instance.LogNamespace != nil {
				instance.LogNamespace.Release()
			}

			delete(s.instances, labId)
		}
		s.instancesMutex.Unlock()

		s.updatesNamespace.Release()
	})
}

/*
 * Lab Created -> Put in deployment schedule
 * Lab Deleted -> Remove from deployment schedule (Only non-running)
 *
 * Lab manually deployed -> Remove from deployment schedule, put in destruction
 * Lab manually destroyed -> Remove from destruction schedule
 *
 * Lab automatically deployed -> Removed from deployment schedule, put in destruction
 * Lab automatically destroyed -> Removed from destruction schedule
 *
 * Lab (manually) redeployed -> Leave everything as-is
 */

func (s *Service) DeployLabCommand(ctx context.Context, labId *string, authUser *auth.AuthenticatedUser) error {
	instanceLab, err := s.validateLabCommand(ctx, labId, authUser)
	if err != nil {
		return err
	}

	// When deploying a lab that has already ended, set its end time to indefinite
	if instanceLab.EndTime != nil && instanceLab.EndTime.Unix() <= time.Now().Unix() {
		instanceLab.EndTime = nil
		if err := s.labRepo.Update(context.Background(), instanceLab); err != nil {
			log.Errorf("Failed to update lab end time: %s", err.Error())
		}
	}

	// Make sure everyone knows the lab is being deployed manually by the user
	s.labEventBus.Publish("lab.manually-deployed", instanceLab)

	return s.DeployLab(instanceLab)
}

func (s *Service) DestroyLabCommand(ctx context.Context, labId *string, authUser *auth.AuthenticatedUser) error {
	instanceLab, err := s.validateLabCommand(ctx, labId, authUser)
	if err != nil {
		return err
	}

	if err := s.DestroyLab(instanceLab); err != nil {
		return err
	}

	s.labEventBus.Publish("lab.deleted", instanceLab)

	return nil
}

func (s *Service) StartNodeCommand(
	ctx context.Context,
	labId string,
	nodeName *string,
	authUser *auth.AuthenticatedUser,
) error {
	instanceLab, instance, err := s.validateNodeCommand(ctx, labId, nodeName, authUser)
	if err != nil {
		return err
	}

	// Don't wait to acquire mutex, just abort immediately if lab is busy
	if !instance.OperationMutex.TryLock() {
		return utils.ErrLabOperationInProgress
	}
	defer instance.OperationMutex.Unlock()

	node := getInstanceNode(instance, *nodeName)

	if node == nil {
		return utils.ErrNodeNotFound
	} else if !node.supportsLifecycle {
		return fmt.Errorf(
			"%w: node '%s' can't be started, stopped or restarted",
			utils.ErrInvalidNodeOperation,
			node.Name,
		)
	}

	instance.DataMutex.Lock()
	nodeState := node.State
	instance.DataMutex.Unlock()

	switch nodeState {
	case deployment.NodeStates.Starting:
		return fmt.Errorf("%w: node is already starting", utils.ErrInvalidNodeOperation)
	case deployment.NodeStates.Running:
		return fmt.Errorf("%w: node is already running", utils.ErrInvalidNodeOperation)
	case deployment.NodeStates.Stopping:
		return fmt.Errorf("%w: node is currently stopping", utils.ErrInvalidNodeOperation)
	}

	s.sendLabUpdate(
		instanceLab, statusmessage.Info(
			"Runtime", fmt.Sprintf("Starting node '%s' of lab '%s'", node.Name, instanceLab.Name),
			"Starting node", "name", instanceLab.Name, "id", instanceLab.UUID, "node", node.Name,
		),
		nil,
	)

	deploymentContext := instance.deploymentContext()

	err = s.deploymentProvider.StartNode(
		deploymentContext,
		instanceLab.InstanceName,
		node.Name,
	)
	if err != nil {
		s.sendLabUpdate(
			instanceLab, statusmessage.Error(
				"Runtime", fmt.Sprintf("Failed to start node '%s' of lab '%s'", node.Name, instanceLab.Name),
				"Failed to start node. Please check Antimony logs for more details.",
				"name", instanceLab.Name, "id", instanceLab.UUID, "node", node.Name, "err", err.Error(),
			),
			nil,
		)

		return err
	}

	s.fetchNode(instance, instanceLab.InstanceName, node, true)

	// Here, we want to send the update to the client but don't tell the user that the node has started yet, as this
	// will be the job of the startup listener.
	s.sendLabUpdate(instanceLab, nil, nil)

	go s.startNodeStartupListener(instanceLab, instance, node, true)

	return nil
}

func (s *Service) StopNodeCommand(
	ctx context.Context,
	labId string,
	nodeName *string,
	authUser *auth.AuthenticatedUser,
) error {
	instanceLab, instance, err := s.validateNodeCommand(ctx, labId, nodeName, authUser)
	if err != nil {
		return err
	}

	// Don't wait to acquire mutex, just abort immediately if lab is busy
	if !instance.OperationMutex.TryLock() {
		return utils.ErrLabOperationInProgress
	}
	defer instance.OperationMutex.Unlock()

	node := getInstanceNode(instance, *nodeName)

	if node == nil {
		return utils.ErrNodeNotFound
	} else if !node.supportsLifecycle {
		return fmt.Errorf(
			"%w: node '%s' can't be started, stopped or restarted",
			utils.ErrInvalidNodeOperation,
			node.Name,
		)
	}

	instance.DataMutex.Lock()
	nodeState := node.State
	instance.DataMutex.Unlock()

	switch nodeState {
	case deployment.NodeStates.Stopping:
		return fmt.Errorf("%w: node is already stopping", utils.ErrInvalidNodeOperation)
	case deployment.NodeStates.Stopped:
		return fmt.Errorf("%w: node is already stopped", utils.ErrInvalidNodeOperation)
	}

	s.sendLabUpdate(
		instanceLab, statusmessage.Info(
			"Runtime", fmt.Sprintf("Stopping node '%s' of lab '%s'", node.Name, instanceLab.Name),
			"Stopping node", "name", instanceLab.Name, "id", instanceLab.UUID, "node", node.Name,
		),
		nil,
	)

	instance.DataMutex.Lock()
	deploymentContext := instance.DeploymentCtx
	node.Reset()
	instance.DataMutex.Unlock()

	err = s.deploymentProvider.StopNode(
		deploymentContext,
		instanceLab.InstanceName,
		node.Name,
	)
	if err != nil {
		s.sendLabUpdate(
			instanceLab, statusmessage.Error(
				"Runtime", fmt.Sprintf("Failed to stop node '%s' of lab '%s'", node.Name, instanceLab.Name),
				"Failed to stop node. Please check Antimony logs for more details.",
				"name", instanceLab.Name, "id", instanceLab.UUID, "node", node.Name, "err", err.Error(),
			),
			nil,
		)

		return err
	}

	s.fetchNode(instance, instanceLab.InstanceName, node, true)

	s.sendLabUpdate(
		instanceLab, statusmessage.Success(
			"Runtime", fmt.Sprintf("Successfully stopped node '%s' of lab '%s'", node.Name, instanceLab.Name),
			"Stop of node was successful", "name", instanceLab.Name, "id", instanceLab.UUID, "node", node.Name,
		),
		nil,
	)

	return nil
}

func (s *Service) RestartNodeCommand(
	ctx context.Context,
	labId string,
	nodeName *string,
	authUser *auth.AuthenticatedUser,
) error {
	instanceLab, instance, err := s.validateNodeCommand(ctx, labId, nodeName, authUser)
	if err != nil {
		return err
	}

	// Don't wait to acquire mutex, just abort immediately if lab is busy
	if !instance.OperationMutex.TryLock() {
		return utils.ErrLabOperationInProgress
	}
	defer instance.OperationMutex.Unlock()

	node := getInstanceNode(instance, *nodeName)

	if node == nil {
		return utils.ErrNodeNotFound
	} else if !node.supportsLifecycle {
		return fmt.Errorf(
			"%w: node '%s' can't be started, stopped or restarted",
			utils.ErrInvalidNodeOperation,
			node.Name,
		)
	}

	instance.DataMutex.Lock()
	nodeState := node.State
	instance.DataMutex.Unlock()

	switch nodeState {
	case deployment.NodeStates.Stopping:
		return fmt.Errorf("%w: node is currently stopping", utils.ErrInvalidNodeOperation)
	case deployment.NodeStates.Starting:
		return fmt.Errorf("%w: node is currently starting", utils.ErrInvalidNodeOperation)
	}

	s.sendLabUpdate(
		instanceLab, statusmessage.Info(
			"Runtime", fmt.Sprintf("Restarting node '%s' of lab '%s'", node.Name, instanceLab.Name),
			"Restarting node", "name", instanceLab.Name, "id", instanceLab.UUID, "node", node.Name,
		),
		nil,
	)

	instance.DataMutex.Lock()
	deploymentContext := instance.DeploymentCtx
	node.Reset()
	instance.DataMutex.Unlock()

	err = s.deploymentProvider.RestartNode(
		deploymentContext,
		instanceLab.InstanceName,
		node.Name,
	)
	if err != nil {
		s.sendLabUpdate(
			instanceLab, statusmessage.Error(
				"Runtime", fmt.Sprintf("Failed to restart node '%s' of lab '%s'", node.Name, instanceLab.Name),
				"Failed to restart node. Please check Antimony logs for more details.",
				"name", instanceLab.Name, "id", instanceLab.UUID, "node", node.Name, "err", err.Error(),
			),
			nil,
		)

		return err
	}

	s.fetchNode(instance, instanceLab.InstanceName, node, true)

	// Here, we want to send the update to the client but don't tell the user that the node has started yet, as this
	// will be the job of the startup listener.
	s.sendLabUpdate(instanceLab, nil, nil)

	go s.startNodeStartupListener(instanceLab, instance, node, true)

	return nil
}

func (s *Service) validateLabCommand(
	ctx context.Context,
	labId *string,
	authUser *auth.AuthenticatedUser,
) (*lab.Lab, error) {
	if labId == nil {
		return nil, fmt.Errorf("%w: no lab specified", utils.ErrLabNotFound)
	}

	instanceLab, err := s.labRepo.GetByUuid(ctx, *labId)
	if err != nil {
		if errors.Is(err, utils.ErrUuidNotFound) {
			return nil, utils.ErrLabNotFound
		}

		return nil, err
	}

	// Deny request if user is not the owner of the requested lab or an admin
	if !authUser.IsAdmin && authUser.UserId != instanceLab.Creator.UUID {
		return nil, utils.ErrNoDeployAccessToLab
	}

	return instanceLab, nil
}

func (s *Service) validateNodeCommand(
	ctx context.Context,
	labId string,
	nodeName *string,
	authUser *auth.AuthenticatedUser,
) (*lab.Lab, *Instance, error) {
	if nodeName == nil {
		return nil, nil, utils.ErrNodeNotFound
	}

	instanceLab, err := s.labRepo.GetByUuid(ctx, labId)
	if err != nil {
		if errors.Is(err, utils.ErrUuidNotFound) {
			return nil, nil, utils.ErrLabNotFound
		}

		return nil, nil, err
	}

	// Deny request if user is not the owner of the requested lab or an admin
	if !authUser.IsAdmin && authUser.UserId != instanceLab.Creator.UUID {
		return nil, nil, utils.ErrNoDestroyAccessToLab
	}

	s.instancesMutex.Lock()
	instance, hasInstance := s.instances[instanceLab.UUID]
	s.instancesMutex.Unlock()

	// Don't allow destroying non-running labs
	if !hasInstance {
		return nil, nil, utils.ErrLabNotRunning
	}

	return instanceLab, instance, nil
}

func (s *Service) GetInstance(labId string) *Instance {
	s.instancesMutex.Lock()
	defer s.instancesMutex.Unlock()

	return s.instances[labId]
}

func (s *Service) DestroyLab(lab *lab.Lab) error {
	s.instancesMutex.Lock()
	instance, hasInstance := s.instances[lab.UUID]
	s.instancesMutex.Unlock()

	if !hasInstance {
		return utils.ErrLabNotRunning
	}

	provider, err := s.getLabProvider(lab)
	if err != nil {
		log.Warn("[Runtime] Destruction of lab failed", "name", lab.Name, "id", lab.UUID, "err", err.Error())
		return err
	}

	// We have to ensure that we cancel any pending deployment operations before destroying the instance
	instance.DeploymentMutex.Lock()
	if instance.DeploymentCancel != nil {
		instance.DeploymentCancel()
	}
	instance.DeploymentMutex.Unlock()

	instance.OperationMutex.Lock()
	defer instance.OperationMutex.Unlock()

	log.Info(
		"[Runtime] Starting destruction of lab",
		"name",
		lab.Name, "id", lab.UUID,
		"instance", lab.InstanceName,
	)

	// Manually set node states to exited to mark the nodes no longer running
	instance.DataMutex.Lock()
	for k := range instance.Nodes {
		instance.Nodes[k].State = deployment.NodeStates.Stopped
		instance.Nodes[k].Interfaces = make([]deployment.NodeInterface, 0)
	}
	instance.DataMutex.Unlock()

	s.updateLabAndSendUpdate(
		lab, instance, InstanceStates.Stopping,
		statusmessage.Info(
			"Runtime", fmt.Sprintf("Destroying lab '%s'", lab.Name),
			"Destruction of lab has begun", "name", lab.Name, "id", lab.UUID,
		),
		instance.LogNamespace,
	)

	err = provider.Destroy(s.ctx, instance.TopologyFile, lab.InstanceName, func(data string) {
		instance.LogNamespace.Send(data)
	})

	if err != nil {
		log.Warn(
			"[Runtime] Destruction of lab failed",
			"name", lab.Name,
			"id", lab.UUID,
			"instance", lab.InstanceName,
			"err", err.Error(),
		)

		s.updateLabAndSendUpdate(
			lab, instance, InstanceStates.Failed,
			statusmessage.Error(
				"Runtime", fmt.Sprintf("Failed to destroy lab '%s': %s", lab.Name, err.Error()),
				"Destruction of lab failed", "name", lab.Name, "id", lab.UUID, "err", err.Error(),
			),
			instance.LogNamespace,
		)

		return utils.ErrProvider
	}

	instance.DataMutex.Lock()
	instance.IsDestroyed = true
	instance.DataMutex.Unlock()

	instance.LogNamespace.Release()
	for k := range instance.Nodes {
		instance.Nodes[k].LogNamespace.Release()
	}

	s.instancesMutex.Lock()
	delete(s.instances, lab.UUID)
	s.instancesMutex.Unlock()

	log.Info(
		"[Runtime] Destruction of lab was successful",
		"name", lab.Name,
		"id", lab.UUID,
		"instance", lab.InstanceName,
	)

	s.sendLabUpdate(
		lab, statusmessage.Success(
			"Runtime", fmt.Sprintf("Successfully destroyed lab '%s'", lab.Name),
			"Destruction of lab was successful", "name", lab.Name, "id", lab.UUID,
		),
		nil,
	)

	return nil
}

func (s *Service) DeployLab(lab *lab.Lab) error {
	provider, err := s.getLabProvider(lab)

	if err != nil {
		log.Error("Failed to deploy lab", "name", lab.Name, "id", lab.UUID, "err", err.Error())

		s.topologyService.SetLastDeployFailed(context.Background(), &lab.Topology, true)
		s.sendLabUpdate(
			lab, statusmessage.Error(
				"Runtime", fmt.Sprintf("Failed to deploy lab '%s': %s", lab.Name, err.Error()),
				"Deployment of lab failed", "name", lab.Name, "id", lab.UUID, "err", err.Error(),
			),
			nil,
		)
		return err
	}

	s.instancesMutex.Lock()
	instance, instanceRunning := s.instances[lab.UUID]

	if !instanceRunning {
		topologyFile, topologyDefinitionString, err := s.storageManager.GetLabEnvironment(
			lab.UUID,
			storage.ClabTopologyFile,
		)

		if err != nil {
			log.Error(
				"Failed to get run environment for lab",
				"name", lab.Name,
				"id", lab.UUID,
				"instance", lab.InstanceName,
				"err", err.Error(),
			)

			// Before the update, so clients that fetch the topology on it see the failure
			s.topologyService.SetLastDeployFailed(context.Background(), &lab.Topology, true)

			s.sendLabUpdate(
				lab, statusmessage.Error(
					"Runtime", fmt.Sprintf("Failed to get environment for lab '%s'", lab.Name),
					"Failed to get environment for lab. Please check Antimony logs for more details.",
					"name", lab.Name, "id", lab.UUID,
				),
				nil,
			)

			s.instancesMutex.Unlock()
			return utils.ErrAntimony
		}

		logNamespace := socket.CreateOutputNamespace[string](
			s.socketManager,
			false,
			&socket.BacklogConfig{
				Capacity: s.config.Streaming.ClabLogBacklog,
				Kind:     utils.RingKindValue,
			},
			true,
			s.canAccessLab(lab.UUID),
			"logs",
			lab.UUID,
		)

		instance, err = s.createInstance(
			lab.InstanceName,
			logNamespace,
			topologyFile,
			topologyDefinitionString,
			lab.UUID,
		)

		if err != nil {
			s.instancesMutex.Unlock()
			return err
		}

		// Set all node state to starting immediately
		for i := range instance.Nodes {
			instance.Nodes[i].State = deployment.NodeStates.Starting
		}

		s.instances[lab.UUID] = instance
	}

	s.instancesMutex.Unlock()

	ctx, cancel := context.WithCancel(context.Background())

	instance.DeploymentMutex.Lock()
	if instance.DeploymentCancel != nil {
		instance.DeploymentCancel()
	}
	instance.DeploymentCtx = ctx
	instance.DeploymentCancel = cancel
	instance.DeploymentMutex.Unlock()

	instance.OperationMutex.Lock()
	defer instance.OperationMutex.Unlock()

	// If the instance has been destroyed in the meantime, ignore deploy command
	if ctx.Err() != nil || instance.IsDestroyed {
		return nil
	}

	log.Info(
		"[Runtime] Starting deployment of lab",
		"name", lab.Name,
		"id", lab.UUID,
		"instance", lab.InstanceName,
	)

	onLog := func(data string) {
		instance.LogNamespace.Send(data)
	}

	if instanceRunning {
		instance.DataMutex.Lock()
		for k := range instance.Nodes {
			instance.Nodes[k].Reset()
		}
		instance.DataMutex.Unlock()

		s.updateLabAndSendUpdate(
			lab, instance, InstanceStates.Deploying,
			statusmessage.Info("Runtime",
				fmt.Sprintf("Redeploying lab '%s'", lab.Name),
				"Starting redeployment of lab", "name", lab.Name, "id", lab.UUID,
			),
			instance.LogNamespace,
		)

		// Redeploy instead of deploy if instance is already running
		err = provider.Redeploy(ctx, instance.TopologyFile, lab.InstanceName, onLog)
	} else {
		s.updateLabAndSendUpdate(
			lab, instance, InstanceStates.Deploying,
			statusmessage.Info("Runtime",
				fmt.Sprintf("Deploying lab '%s'", lab.Name),
				"Starting deployment of lab", "name", lab.Name, "id", lab.UUID,
			),
			instance.LogNamespace,
		)

		err = provider.Deploy(ctx, instance.TopologyFile, lab.InstanceName, onLog)
	}

	if err != nil {
		// Ignore the error if the context was canceled and the deployment was aborted
		if ctx.Err() != nil {
			return nil
		}

		log.Warn(
			"[Runtime] Deployment of lab failed",
			"name", lab.Name,
			"id", lab.UUID,
			"instance", lab.InstanceName,
			"err", err.Error(),
		)

		// The providers might not clean up after a failed deployment, so we have to destroy the nodes that were
		// already deployed and currently starting or running.
		destroyErr := provider.Destroy(s.ctx, instance.TopologyFile, lab.InstanceName, func(data string) {
			instance.LogNamespace.Send(data)
		})

		if destroyErr != nil {
			log.Warn(
				"[Runtime] Destruction of failed lab failed",
				"name", lab.Name,
				"id", lab.UUID,
				"instance", lab.InstanceName,
				"err", destroyErr.Error(),
			)
		}

		// If the deployment failed, set all the node states to stopped as they are not actually starting now
		instance.DataMutex.Lock()
		for k := range instance.Nodes {
			instance.Nodes[k].State = deployment.NodeStates.Stopped
		}
		instance.DataMutex.Unlock()

		s.topologyService.SetLastDeployFailed(context.Background(), &lab.Topology, true)

		s.updateLabAndSendUpdate(
			lab, instance, InstanceStates.Failed,
			statusmessage.Error("Runtime",
				fmt.Sprintf("Failed to deploy lab '%s': %s", lab.Name, err.Error()),
				"Deployment of lab failed", "name", lab.Name, "id", lab.UUID, "err", err.Error(),
			),
			instance.LogNamespace,
		)
		return utils.ErrProvider
	}

	// Fetch and attach lab inspect info to nodes
	err = s.inspectLabAndUpdateNodes(instance, lab.InstanceName, func(data string) {
		instance.LogNamespace.Send(data)
	})

	if err != nil {
		// Ignore the error if the context was canceled and the deployment was aborted
		if ctx.Err() != nil {
			return nil
		}

		log.Warn(
			"[Runtime] Inspection of lab failed",
			"name", lab.Name,
			"id", lab.UUID,
			"instance", lab.InstanceName,
			"err", err.Error(),
		)

		s.topologyService.SetLastDeployFailed(context.Background(), &lab.Topology, true)

		s.updateLabAndSendUpdate(lab, instance, InstanceStates.Failed,
			statusmessage.Warning("Runtime",
				fmt.Sprintf("Failed to inspect lab '%s': %s", lab.Name, err.Error()),
				"Inspection of lab failed", "name", lab.Name, "id", lab.UUID, "err", err.Error(),
			),
			instance.LogNamespace,
		)
		return utils.ErrProvider
	}

	instance.DataMutex.Lock()
	instance.Recovered = false
	instance.Deployed = time.Now()
	instance.DataMutex.Unlock()

	for k := range instance.Nodes {
		if instance.Nodes[k].State == deployment.NodeStates.Stopped {
			continue
		}

		err = s.deploymentProvider.StreamContainerLogs(
			ctx,
			instance.Name,
			instance.Nodes[k].Name,
			instance.Nodes[k].LogNamespace.Send,
		)

		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil
			}

			log.Warn(
				"[Runtime] Starting of node log streaming has failed",
				"name", instance.Name,
				"id", lab.UUID,
				"instance", instance.Name,
				"nodeName", instance.Nodes[k].Name,
				"err", err.Error(),
			)
		}

		go s.startNodeStartupListener(lab, instance, instance.Nodes[k], false)
	}

	log.Info(
		"[Runtime] Deployment of lab was successful",
		"name", lab.Name,
		"id", lab.UUID,
		"instance", instance.Name,
	)

	// Before the update, so clients that fetch the topology on it see the success
	s.topologyService.SetLastDeployFailed(context.Background(), &lab.Topology, false)

	s.updateLabAndSendUpdate(lab, instance, InstanceStates.Running,
		statusmessage.Success(
			"Runtime", fmt.Sprintf("Successfully deployed lab '%s'", lab.Name),
			"Deployment of lab was successful", "name", lab.Name, "id", lab.UUID,
		),
		instance.LogNamespace,
	)

	return nil
}

func (s *Service) registerProviderEventListener(ctx context.Context) {
	_ = s.deploymentProvider.RegisterListener(ctx, func(instanceName string, nodeName string) {
		var targetLabId string
		var targetInstance *Instance
		var targetNode *InstanceNode

		s.instancesMutex.Lock()
		instances := maps.Clone(s.instances)
		s.instancesMutex.Unlock()

		for labId, instance := range instances {
			if instance.Name != instanceName {
				continue
			}

			instance.DataMutex.Lock()
			if node, ok := instance.Nodes[nodeName]; ok {
				targetLabId = labId
				targetInstance = instance
				targetNode = node
			}
			instance.DataMutex.Unlock()

			break
		}

		if targetLabId != "" && s.fetchNode(targetInstance, targetInstance.Name, targetNode, false) {
			if targetLab, err := s.labRepo.GetByUuid(ctx, targetLabId); err == nil {
				s.sendLabUpdate(targetLab, nil, nil)
			}
		}
	})
}

func (s *Service) startNodeStartupListener(
	lab *lab.Lab,
	instance *Instance,
	node *InstanceNode,
	startStreamingLogs bool,
) {
	deploymentContext := instance.deploymentContext()
	ctxTimeout, cancel := context.WithTimeout(deploymentContext, 10*time.Minute)
	defer cancel()

	log.Debug(
		"[Startup] Starting startup launcher for node",
		"lab", lab.ID,
		"node", node.Name,
	)

	err := s.waitForNodeStarted(ctxTimeout, instance.Name, node.Name, node.Kind)

	if startStreamingLogs {
		err := s.deploymentProvider.StreamContainerLogs(
			deploymentContext,
			instance.Name,
			node.Name,
			node.LogNamespace.Send,
		)

		if err != nil {
			if errors.Is(deploymentContext.Err(), context.Canceled) {
				return
			}

			log.Warn(
				"[Runtime] Starting of node log streaming has failed",
				"name", instance.Name,
				"id", lab.UUID,
				"instance", instance.Name,
				"nodeName", node.Name,
				"err", err.Error(),
			)
		}
	}

	if err != nil {
		// Ignore the error if the context was canceled and the deployment was aborted
		if errors.Is(deploymentContext.Err(), context.Canceled) {
			return
		}

		instance.DataMutex.Lock()
		node.State = deployment.NodeStates.Stopped
		instance.DataMutex.Unlock()

		log.Error(
			"Node did not start.",
			"err", err.Error(),
			"lab", lab.UUID,
			"node", node.Name,
		)

		s.sendLabUpdate(
			lab, statusmessage.Error(
				"Runtime", fmt.Sprintf("Node '%s' of lab '%s' failed to start", node.Name, lab.Name),
				"Node failed to start. Please check Antimony logs for more details.",
				"name", lab.Name, "id", lab.UUID, "node", node.Name, "err", err.Error(),
			),
			instance.LogNamespace,
		)

		return
	}

	log.Debug("[Startup] Node has started", "lab", lab.ID, "node", node.Name)

	s.onNodeStarted(lab, instance, node)
}

// sshProbe asks the node's own SSH server for a connection. BatchMode makes a
// reachable-but-unauthenticated server fail fast with "Permission denied"
// instead of prompting, so we can tell "server up" from "nothing listening".
var sshProbe = []string{
	"ssh",
	"-o", "BatchMode=yes",
	"-o", "StrictHostKeyChecking=no",
	"-o", "ConnectTimeout=5",
	"admin@localhost", "true",
}

// sshProbeShell runs the probe through the node's shell, which reports a missing ssh client as exit code 127 itself.
// The runtimes report a command they can't start differently, Docker as an exit code and Kubernetes as an error.
var sshProbeShell = []string{"sh", "-c", `command -v ssh >/dev/null || exit 127; exec "$@"`, "sh"}

// waitForNodeStarted blocks until the node's SSH server accepts connections,
// or until it's clear the node has no SSH server to wait for. It returns
// ctx.Err() if the context expires first.
func (s *Service) waitForNodeStarted(
	ctx context.Context,
	instanceName string,
	nodeName string,
	nodeKind string,
) error {
	probe := sshProbe
	if kindConfig, ok := s.nodeKindConfigs[nodeKind]; ok && kindConfig.SSHNamespace != nil {
		// Some kinds run their SSH server in a network namespace of their own (e.g., XRd)
		probe = append([]string{"ip", "netns", "exec", *kindConfig.SSHNamespace}, sshProbe...)
	}
	probe = slices.Concat(sshProbeShell, probe)

	for {
		out, code, err := s.deploymentProvider.Exec(ctx, instanceName, nodeName, probe)

		switch {
		case errors.Is(err, utils.ErrNodeNotRunning):
			// Container not running yet: retry.
		case err != nil:
			return err
		case code == 0:
			// SSH accepted the connection.
			return nil
		case code == 126 || code == 127:
			// No ssh client in the node, so there is no server to wait for.
			return nil
		case code == 255 && sshServerResponded(out):
			// A server answered and rejected our credentials: it's up.
			return nil
		case code == 255:
			// Nothing listening yet: retry.
		default:
			return fmt.Errorf("unexpected exit %d from ssh probe: %s", code, strings.TrimSpace(out))
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// sshServerResponded reports whether ssh's output came from a live server (auth or host-key stage) rather than from
// failing to connect at all.
func sshServerResponded(out string) bool {
	for _, marker := range []string{
		"Permission denied",
		"Host key verification",
		"Too many authentication failures",
	} {
		if strings.Contains(out, marker) {
			return true
		}
	}
	return false
}

func (s *Service) onNodeStarted(
	lab *lab.Lab,
	instance *Instance,
	node *InstanceNode,
) {
	deploymentContext := instance.deploymentContext()

	interfaces, err := s.deploymentProvider.GetNetworkInterfaces(deploymentContext, instance.Name, node.Name)

	interfaces = lo.Filter(interfaces, func(i deployment.NodeInterface, _ int) bool {
		for _, p := range s.config.Capture.ExcludedInterfaces {
			if ok, _ := path.Match(p, i.Name); ok {
				return false
			}
		}
		return true
	})

	instance.DataMutex.Lock()

	// Ignore the error if the context was canceled and the deployment was aborted
	if deploymentContext.Err() != nil {
		instance.DataMutex.Unlock()
		return
	}

	if err != nil {
		log.Warn(
			"Failed to get interfaces for node",
			"lab", lab.UUID,
			"container", node.ContainerId,
			"err", err.Error(),
		)

		interfaces = make([]deployment.NodeInterface, 0)
	}

	node.SetReady(interfaces)

	containerId := node.ContainerId

	instance.DataMutex.Unlock()

	s.monitor.AddNode(deploymentContext, s.canAccessLab(lab.UUID), instance.Name, node.Name, containerId)

	s.sendLabUpdate(
		lab, statusmessage.Success(
			"Runtime", fmt.Sprintf("Node '%s' of lab '%s' has started", node.Name, lab.Name),
			"Node has started", "name", lab.Name, "id", lab.UUID, "node", node.Name,
		),
		nil,
	)
}

func (s *Service) createInstance(
	name string,
	logNamespace *socket.OutputNamespace[string],
	topologyFile string,
	topologyDefinitionString string,
	labId string,
) (*Instance, error) {
	var topologyDefinition clabtypes.TopologyDefinition

	err := s.schemaService.ParseClabTopology(topologyDefinitionString, &topologyDefinition, new(any))
	if err != nil {
		log.Error(
			"Failed to parse topology definition for newly created instance",
			"instance", name,
			"err", err.Error(),
		)
		return nil, utils.ErrAntimony
	}

	nodes, err := s.createNodesFromTopology(topologyDefinition, labId)
	if err != nil {
		log.Error(
			"Failed to get nodes from topology definition for newly created instance",
			"lab", labId,
			"instance", name,
			"err", err.Error(),
		)
		return nil, utils.ErrAntimony
	}

	return &Instance{
		Name:              name,
		Deployed:          time.Now(),
		LatestStateChange: time.Now(),
		State:             InstanceStates.Deploying,
		Recovered:         false,
		OperationMutex:    sync.Mutex{},
		DataMutex:         sync.Mutex{},
		DeploymentCancel:  nil,
		DeploymentMutex:   sync.Mutex{},
		LogNamespace:      logNamespace,
		TopologyFile:      topologyFile,
		Nodes:             nodes,
		IsDestroyed:       false,
	}, nil
}

// getLabProvider returns the provider that deploys and destroys a lab, which depends on the type of its topology.
// Everything else is the deployment provider, since a deployed netlab lab is a containerlab lab.
func (s *Service) getLabProvider(lab *lab.Lab) (deployment.Provider, error) {
	if lab.TopologyType == topology.Types.Netlab {
		if s.netlabProvider == nil {
			return nil, fmt.Errorf("%w: netlab isn't enabled on this server", utils.ErrProvider)
		}

		return s.netlabProvider, nil
	}

	return s.deploymentProvider, nil
}

// CreateNetlabTopology runs netlab create for a lab of a netlab topology when the lab is created, and returns the
// containerlab topology netlab generated. netlab failing is the topology's fault, its output tells why.
func (s *Service) CreateNetlabTopology(
	ctx context.Context,
	lab *lab.Lab,
	netlabTopologyFile string,
	labRunDirectory string,
	subnets deployment.MgmtSubnets,
) (string, error) {
	if s.netlabProvider == nil {
		return "", fmt.Errorf("%w: netlab isn't enabled on this server", utils.ErrProvider)
	}

	var output []string
	if err := s.netlabProvider.Create(
		ctx,
		netlabTopologyFile,
		lab.InstanceName,
		labRunDirectory,
		subnets,
		func(line string) {
			output = append(output, line)
		},
	); err != nil {
		return "", fmt.Errorf("%w: netlab create failed:\n%s", utils.ErrInvalidTopology, strings.Join(output, "\n"))
	}

	_, definitionString, err := s.storageManager.GetLabEnvironment(lab.UUID, storage.ClabTopologyFile)
	if err != nil {
		return "", err
	}

	return definitionString, nil
}

func (s *Service) createNodesFromTopology(
	topologyDefinition clabtypes.TopologyDefinition,
	labId string,
) (map[string]*InstanceNode, error) {
	topologyContent := topologyDefinition.Topology
	if topologyContent == nil || len(topologyContent.Nodes) == 0 {
		return nil, errors.New("topology definition has no nodes")
	}

	result := make(map[string]*InstanceNode, len(topologyContent.Nodes))
	for nodeName := range topologyContent.Nodes {
		// Resolves the kind like containerlab: node, then its group, then the defaults
		kind := topologyContent.GetNodeKind(nodeName)

		nodeLogNamespace := socket.CreateOutputNamespace[string](
			s.socketManager,
			false,
			&socket.BacklogConfig{
				Capacity: s.config.Streaming.ContainerLogBacklog,
				Kind:     utils.RingKindValue,
			},
			true,
			s.canAccessLab(labId),
			"logs",
			labId,
			nodeName,
		)

		result[nodeName] = &InstanceNode{
			Name:              nodeName,
			Kind:              kind,
			supportsLifecycle: supportsLifecycle(topologyContent, nodeName, kind),
			State:             deployment.NodeStates.Stopped,
			Interfaces:        make([]deployment.NodeInterface, 0),
			LogNamespace:      nodeLogNamespace,
		}
	}

	return result, nil
}

// fetchNode re-inspects a single node and applies any state change to it.
//
// It reports whether the node's state actually changed. A node that is missing from the inspect
// output while the lab deploys may simply not be created yet, so it is treated as unchanged. Once
// the lab is deployed, a missing node has lost its container and is stopped.
func (s *Service) fetchNode(
	instance *Instance,
	instanceName string,
	node *InstanceNode,
	sendLogs bool,
) bool {
	var onLog func(string)

	if sendLogs && instance.LogNamespace != nil {
		onLog = func(data string) {
			instance.LogNamespace.Send(data)
		}
	}

	nodeContainer, err := s.deploymentProvider.InspectNode(
		instance.deploymentContext(),
		instance.TopologyFile,
		instanceName,
		node.Name,
		onLog,
	)
	if errors.Is(err, utils.ErrNodeNotFound) || errors.Is(err, utils.ErrLabNotRunning) {
		return s.stopMissingNode(instance, instanceName, node)
	}
	if err != nil {
		log.Warn(
			"Failed to inspect a node",
			"instance", instanceName,
			"node", node.Name,
			"err", err.Error(),
		)

		return false
	}

	instance.DataMutex.Lock()

	// If the state hasn't changed, there is no need to update anything
	if node.State == nodeContainer.State {
		instance.DataMutex.Unlock()

		return false
	}

	s.updateNodeWithContainer(node, nodeContainer)

	instance.DataMutex.Unlock()

	return true
}

// stopMissingNode marks a node whose container is gone as stopped, unless the lab is still being deployed and the
// container might just not exist yet. It reports whether the node's state changed.
func (s *Service) stopMissingNode(instance *Instance, instanceName string, node *InstanceNode) bool {
	instance.DataMutex.Lock()
	defer instance.DataMutex.Unlock()

	if instance.State == InstanceStates.Deploying || node.State == deployment.NodeStates.Stopped {
		return false
	}

	log.Info("The container of a node is gone, marking it as stopped", "instance", instanceName, "node", node.Name)

	node.Reset()
	node.State = deployment.NodeStates.Stopped

	return true
}

func (s *Service) inspectLabAndUpdateNodes(
	instance *Instance,
	instanceName string,
	onLog func(data string),
) error {
	inspectContainers, err := s.deploymentProvider.InspectLab(
		instance.deploymentContext(),
		instance.TopologyFile,
		instanceName,
		onLog,
	)

	instance.DataMutex.Lock()
	defer instance.DataMutex.Unlock()

	for k := range instance.Nodes {
		// If the inspect failed, just set all nodes to the stopped state
		if err != nil {
			instance.Nodes[k].State = deployment.NodeStates.Stopped
			continue
		}

		targetContainer, ok := lo.Find(inspectContainers, func(container deployment.InspectContainer) bool {
			return container.Name == instance.Nodes[k].Name
		})
		if !ok {
			instance.Nodes[k].State = deployment.NodeStates.Stopped
			log.Warn("Failed to find node in inspect output", "node", instance.Nodes[k].Name, "lab", instanceName)
			continue
		}

		instance.Nodes[k].Reset()
		s.updateNodeWithContainer(instance.Nodes[k], targetContainer)
	}

	return err
}

// updateNodeWithContainer updates a node with the information from a container inspect.
// It is expected that the [instance.DataMutex] of the node is locked during the call of this function.
func (s *Service) updateNodeWithContainer(
	node *InstanceNode,
	container deployment.InspectContainer,
) {
	node.State = container.State

	// For consistency, we clear the IP, container ID and container name fields when the node is stopped, even though
	// the deployment provider might supply them.
	if container.State == deployment.NodeStates.Stopped {
		node.ContainerId = ""
		node.ContainerName = ""
		node.IPv4 = ""
		node.IPv6 = ""
	} else {
		node.ContainerId = container.ContainerId
		node.ContainerName = container.ContainerName
		node.IPv4 = container.IPv4Address
		node.IPv6 = container.IPv6Address
	}
}

// updateLabAndSendUpdate Updates the state of a lab and sends various notification updates.
// If the status message is set, all users will receive the status message.
// If the serverlog namespace is set, the serverlog content of the status message is also sent to the provided namespace.
func (s *Service) updateLabAndSendUpdate(
	lab *lab.Lab,
	instance *Instance,
	state InstanceState,
	statusMessage *statusmessage.Message,
	logNamespace *socket.OutputNamespace[string],
) {
	instance.DataMutex.Lock()
	instance.State = state
	instance.LatestStateChange = time.Now()
	instance.DataMutex.Unlock()

	s.sendLabUpdate(lab, statusMessage, logNamespace)
}

func (s *Service) sendLabUpdate(
	lab *lab.Lab,
	statusMessage *statusmessage.Message,
	logNamespace *socket.OutputNamespace[string],
) {
	update := instanceUpdate{
		LabId: &lab.UUID,
	}

	// Send the update to all connected users that have access to the lab
	s.updatesNamespace.SendToMatches(update, canAccessLab(lab))

	if statusMessage != nil {
		s.statusMessageNamespace.SendToMatches(*statusMessage, canAccessLab(lab))

		if logNamespace != nil {
			logNamespace.Send(statusMessage.LogContent)
		}
	}
}

// reviveInstances runs whenever the application is started and attempts to restore instances from running containers
// and database entries.
func (s *Service) reviveInstances() {
	ctx := context.Background()

	savedLabs, err := s.labRepo.GetAll(ctx, nil)
	if err != nil {
		log.Fatal("[Runtime] Failed to load labs from database. Exiting.", "err", err.Error())
		return
	}

	result, err := s.deploymentProvider.InspectLabs(ctx, nil)
	if err != nil {
		log.Fatal("[Runtime] Failed to retrieve containers from clab inspect. Exiting.", "err", err.Error())
		return
	}

	restoredLabs := 0

	for _, savedLab := range savedLabs {
		containers, isCurrentlyDeployed := result[savedLab.InstanceName]

		if !isCurrentlyDeployed {
			// If the lab's start time is in the future, notify the scheduler to schedule the lab
			if savedLab.StartTime.Unix() >= time.Now().Unix() {
				s.labEventBus.Publish("lab.created", &savedLab)
				restoredLabs++
			}
			continue
		}

		topologyFile, definitionString, err := s.storageManager.GetLabEnvironment(
			savedLab.UUID,
			storage.ClabTopologyFile,
		)
		if err != nil {
			log.Error(
				"[NECRO] Failed to read topology for revived lab. Skipping",
				"lab", savedLab.UUID,
				"err", err.Error(),
			)
			continue
		}

		var topologyDefinition clabtypes.TopologyDefinition
		err = s.schemaService.ParseClabTopology(definitionString, &topologyDefinition, new(any))
		if err != nil {
			log.Error(
				"[NECRO] Failed to parse topology definition for revived lab. Skipping",
				"lab", savedLab.UUID,
				"err", err.Error(),
			)
			continue
		}

		logNamespace := socket.CreateOutputNamespace[string](
			s.socketManager,
			false,
			&socket.BacklogConfig{
				Capacity: s.config.Streaming.ClabLogBacklog,
				Kind:     utils.RingKindValue,
			},
			true,
			s.canAccessLab(savedLab.UUID),
			"logs",
			savedLab.UUID,
		)

		nodes, err := s.createNodesFromTopology(topologyDefinition, savedLab.UUID)
		if err != nil {
			log.Error(
				"[NECRO] Failed to get nodes from topology definition for revived lab. Skipping",
				"lab", savedLab.UUID,
				"instance", savedLab.InstanceName,
				"err", err.Error(),
			)
			continue
		}

		deploymentCtx, deploymentCancel := context.WithCancel(context.Background())

		for i := range nodes {
			nodeContainer, ok := lo.Find(containers, func(container deployment.InspectContainer) bool {
				return container.Name == nodes[i].Name
			})
			if !ok {
				log.Warn("Failed to find node in inspect output", "node", nodes[i].Name, "lab", savedLab.InstanceName)
				continue
			}

			// Attach runtime information to nodes
			nodes[i].Reset()
			s.updateNodeWithContainer(nodes[i], nodeContainer)

			if nodes[i].State != deployment.NodeStates.Stopped {
				err := s.deploymentProvider.StreamContainerLogs(
					deploymentCtx,
					savedLab.InstanceName,
					nodes[i].Name,
					nodes[i].LogNamespace.Send,
				)

				if err != nil {
					log.Error(
						"[NECRO] Failed to setup container log stream for container",
						"lab", savedLab.UUID,
						"node", nodes[i].Name,
						"containerId", nodes[i].ContainerId,
						"err", err.Error(),
					)
				}
			}
		}

		instance := &Instance{
			Name:              savedLab.InstanceName,
			State:             InstanceStates.Running,
			Nodes:             nodes,
			Deployed:          time.Now(),
			LatestStateChange: time.Now(),
			Recovered:         true,
			TopologyFile:      topologyFile,
			LogNamespace:      logNamespace,
			DeploymentCtx:     deploymentCtx,
			DeploymentCancel:  deploymentCancel,
			DeploymentMutex:   sync.Mutex{},
			IsDestroyed:       false,
		}

		// Attach startup listeners to nodes that are currently running or starting
		for i := range nodes {
			if nodes[i].State == deployment.NodeStates.Running ||
				nodes[i].State == deployment.NodeStates.Starting {
				go s.startNodeStartupListener(&savedLab, instance, nodes[i], false)
			}
		}

		s.instancesMutex.Lock()
		s.instances[savedLab.UUID] = instance
		s.instancesMutex.Unlock()

		s.labEventBus.Publish("lab.restored", &savedLab)
		restoredLabs++
	}

	log.Infof("[Runtime] Successfully restored %d labs", restoredLabs)
}

func (s *Service) canAccessLab(labId string) socket.AccessCheck {
	return func(user *auth.AuthenticatedUser) bool {
		if user.IsAdmin {
			return true
		}

		targetLab, err := s.labRepo.GetByUuid(context.Background(), labId)
		return err == nil && slices.Contains(user.Collections, targetLab.Collection.Name)
	}
}

func (s *Service) GetNodeKindsConfig() map[string]NodeKindConfig {
	return s.nodeKindConfigs
}

// GetInstanceNode returns a copy of the instance node with a given combination of identifiers.
//
// Possible identifiers:
//   - containerId
//   - labId + nodeName
//   - instanceName + nodeName
//   - collectionName + labName + nodeName
//
// Optinally, an [auth.AuthenticatedUser] can be provided to only allow access if the user has access to the lab.
func (s *Service) GetInstanceNode(
	ctx context.Context,
	labId *string,
	instanceName *string,
	collectionName *string,
	labName *string,
	nodeName *string,
	containerId *string,
	authUser *auth.AuthenticatedUser,
) (InstanceNode, string, error) {
	var targetLab *lab.Lab
	var labError error

	var targetInstance *Instance
	var targetNodeName string

	switch {
	case containerId != nil:
		s.instancesMutex.Lock()
		instancesCopy := maps.Clone(s.instances)
		s.instancesMutex.Unlock()

		for k := range instancesCopy {
			instancesCopy[k].DataMutex.Lock()
			nodeName, ok := lo.FindKeyBy(instancesCopy[k].Nodes, func(k string, n *InstanceNode) bool {
				return n.ContainerId == *containerId
			})
			instancesCopy[k].DataMutex.Unlock()

			if ok {
				if targetLab, labError = s.labRepo.GetByUuid(ctx, k); labError == nil {
					targetInstance, targetNodeName = instancesCopy[k], nodeName
				}
				break
			}
		}

		// If the target instance was not found but the lab was, the node is missing
		if targetInstance == nil && labError == nil {
			return InstanceNode{}, "", utils.ErrNodeNotFound
		}
	case labId != nil && nodeName != nil:
		if targetLab, labError = s.labRepo.GetByUuid(ctx, *labId); labError == nil {
			s.instancesMutex.Lock()
			targetInstance, targetNodeName = s.instances[targetLab.UUID], *nodeName
			s.instancesMutex.Unlock()
		}
	case instanceName != nil && nodeName != nil:
		s.instancesMutex.Lock()
		instancesCopy := maps.Clone(s.instances)
		s.instancesMutex.Unlock()

		labId, ok := lo.FindKeyBy(instancesCopy, func(k string, i *Instance) bool {
			return i.Name == *instanceName
		})

		if ok {
			if targetLab, labError = s.labRepo.GetByUuid(ctx, labId); labError == nil {
				instancesCopy[labId].DataMutex.Lock()
				targetInstance, targetNodeName = instancesCopy[labId], *nodeName
				instancesCopy[labId].DataMutex.Unlock()
			}
		}
	case collectionName != nil && labName != nil && nodeName != nil:
		if targetLab, labError = s.labRepo.GetByCollectionAndName(ctx, *collectionName, *labName); labError == nil {
			s.instancesMutex.Lock()
			targetInstance, targetNodeName = s.instances[targetLab.UUID], *nodeName
			s.instancesMutex.Unlock()
		}
	default:
		return InstanceNode{}, "", utils.ErrInvalidSocketRequest
	}

	if errors.Is(labError, utils.ErrUuidNotFound) || errors.Is(labError, utils.ErrLabNotFound) {
		return InstanceNode{}, "", utils.ErrLabNotFound
	}
	if labError != nil {
		return InstanceNode{}, "", labError
	}

	// Deny action if the user doesn't have access to the node's lab
	if targetLab != nil && authUser != nil && !authUser.IsAdmin &&
		!slices.Contains(authUser.Collections, targetLab.Collection.Name) {
		return InstanceNode{}, "", utils.ErrNoAccessToLab
	}

	if targetInstance == nil {
		return InstanceNode{}, "", utils.ErrLabNotRunning
	}

	targetInstance.DataMutex.Lock()
	defer targetInstance.DataMutex.Unlock()

	node, ok := targetInstance.Nodes[targetNodeName]
	if !ok {
		return InstanceNode{}, "", utils.ErrNodeNotFound
	}

	nodeCopy := *node
	nodeCopy.Interfaces = slices.Clone(node.Interfaces)

	return nodeCopy, targetInstance.Name, nil
}

func (s *Service) IsRunning(labId string) bool {
	s.instancesMutex.Lock()
	defer s.instancesMutex.Unlock()

	_, hasInstance := s.instances[labId]

	return hasInstance
}

func (s *Service) CanDelete(labId string) bool {
	s.instancesMutex.Lock()
	instance, hasInstance := s.instances[labId]
	s.instancesMutex.Unlock()

	if !hasInstance {
		return true
	}

	instance.DataMutex.Lock()
	defer instance.DataMutex.Unlock()

	return instance.State == InstanceStates.Failed
}

// kindsWithoutContainer are the kinds whose nodes aren't a container of the lab that could be started and
// stopped, like bridges, the host itself or containers and clusters that are created outside the lab.
var kindsWithoutContainer = []string{"bridge", "ovs-bridge", "host", "ext-container", "k8s-kind"}

// supportsLifecycle reports whether a node can be started, stopped, and restarted. Besides nodes without a container
// of their own, containerlab's node lifecycle doesn't support nodes that share the network namespace of the host
// or of another container, and nodes whose container is removed once it stops.
func supportsLifecycle(topology *clab.Topology, nodeName, kind string) bool {
	networkMode := topology.GetNodeNetworkMode(nodeName)

	return !slices.Contains(kindsWithoutContainer, kind) &&
		networkMode != "host" &&
		!strings.HasPrefix(networkMode, "container:") &&
		!topology.GetNodeAutoRemove(nodeName)
}

func getNodeKindConfigs(path string) map[string]NodeKindConfig {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Infof("No kind config file was specified: %s", err)
		return make(map[string]NodeKindConfig)
	}

	log.Info("Loaded container kinds config file.", "file", path)

	var configs map[string]NodeKindConfig
	if err := yaml.Unmarshal(data, &configs); err != nil {
		log.Warnf("Failed to parse node kind config: %s", err)
		return make(map[string]NodeKindConfig)
	}

	for kind, nodeConfig := range configs {
		configs[kind] = nodeConfig
	}

	return configs
}

// getInstanceNode looks a node up by name under the instance's data lock.
func getInstanceNode(instance *Instance, nodeName string) *InstanceNode {
	instance.DataMutex.Lock()
	defer instance.DataMutex.Unlock()

	for _, node := range instance.Nodes {
		if node.Name == nodeName {
			return node
		}
	}

	return nil
}

func canAccessLab(lab *lab.Lab) func(user *auth.AuthenticatedUser) bool {
	return func(user *auth.AuthenticatedUser) bool {
		return user.IsAdmin || slices.Contains(user.Collections, lab.Collection.Name)
	}
}
