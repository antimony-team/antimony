package shell

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/log"
	"golang.org/x/crypto/ssh"

	"github.com/antimony-team/antimony/server/src/auth"
	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/domain/device"
	"github.com/antimony-team/antimony/server/src/domain/lab"
	"github.com/antimony-team/antimony/server/src/runtime/instance"
	"github.com/antimony-team/antimony/server/src/socket"
	"github.com/antimony-team/antimony/server/src/utils"
)

// sshConnectTimeout is how long opening an SSH session on a node may take before the shell falls back to an exec
// session in the node
const sshConnectTimeout = 10 * time.Second

type Service struct {
	config *config.AntimonyConfig

	openShells      map[string]*shellConfig
	openShellsMutex sync.Mutex

	// userShellCounts counts each user's shells against the shell limit, the open ones and the ones being opened
	userShellCounts map[string]int

	defaultSshAuth []ssh.AuthMethod

	labRepo         *lab.Repository
	instanceService *instance.Service
	deviceService   *device.Service

	socketManager *socket.Manager

	deploymentProvider deployment.Provider

	controlNamespace *socket.OutputNamespace[shellControlData]

	// cancel stops the shell manager worker. It is called by Close.
	cancel    context.CancelFunc
	closeOnce sync.Once
}

type shellConfig struct {
	owner        *auth.AuthenticatedUser
	labId        string
	node         string
	shellSession deployment.ShellExecSession
	// openedAt orders the user's shells, so their tabs are in the same order in every browser tab
	openedAt time.Time
	// lastInteraction is written by the shell's data handler and read by the inactivity check
	lastInteraction atomic.Int64
	dataNamespace   *socket.IONamespace[string, byte]
}

type sshSession struct {
	io.Reader
	io.Writer
	session *ssh.Session
	client  *ssh.Client

	// writeMutex keeps writes and closing the stdin pipe apart, an SSH channel must not be written to while it is
	// closed
	writeMutex sync.Mutex
}

func CreateService(
	config *config.AntimonyConfig,
	labRepo *lab.Repository,
	instanceService *instance.Service,
	deviceService *device.Service,
	socketManager *socket.Manager,
	deploymentProvider deployment.Provider,
) *Service {
	ctx, cancel := context.WithCancel(context.Background())

	service := &Service{
		config:          config,
		labRepo:         labRepo,
		instanceService: instanceService,
		deviceService:   deviceService,

		openShells:         make(map[string]*shellConfig),
		userShellCounts:    make(map[string]int),
		openShellsMutex:    sync.Mutex{},
		defaultSshAuth:     getSshKeyAuth(),
		deploymentProvider: deploymentProvider,
		socketManager:      socketManager,

		cancel:    cancel,
		closeOnce: sync.Once{},
	}

	service.controlNamespace = socket.CreateOutputNamespace[shellControlData](
		socketManager, false, nil, false, nil, "shell-control",
	)

	go service.runManager(ctx)

	return service
}

func (s *Service) OpenShell(
	ctx context.Context,
	instanceName string,
	node *instance.InstanceNode,
) (deployment.ShellExecSession, error) {
	// The node's SSH server and software aren't usable before the node is ready
	if !node.IsReady {
		return nil, utils.ErrNodeNotRunning
	}

	if connection, err := s.openSshSession(instanceName, node); err == nil {
		return connection, nil
	}

	log.Debug(
		"[Shell] Unable to open SSH session to node. Falling back to interactive shell.",
		"kind",
		node.Kind,
		"node",
		node.ContainerId,
	)

	return s.deploymentProvider.ExecInteractive(
		ctx,
		instanceName,
		node.Name,
		// We want to try and use /bin/bash and fall back to /bin/sh if it's not available
		[]string{"sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash || exec sh"},
	)
}

// Close stops the shell manager worker, terminates all open shells, and releases the control namespace.
// It is safe to call more than once.
func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.cancel()

		s.openShellsMutex.Lock()
		openShells := maps.Clone(s.openShells)
		s.openShells = make(map[string]*shellConfig)
		s.userShellCounts = make(map[string]int)
		s.openShellsMutex.Unlock()

		for shellId, shell := range openShells {
			if err := s.closeShell(shellId, shell, "the server is shutting down"); err != nil {
				log.Errorf("Failed to close shell: %s", err.Error())
			}
		}

		s.controlNamespace.Release()
	})
}

func (s *Service) FetchShellsCommand(
	ctx context.Context,
	labId string,
	authUser *auth.AuthenticatedUser,
) ([]shellData, error) {
	targetLab, err := s.labRepo.GetByUuid(ctx, labId)
	if err != nil {
		return nil, err
	}

	if !authUser.IsAdmin && !slices.Contains(authUser.Collections, targetLab.Collection.Name) {
		return nil, utils.ErrNoAccessToLab
	}

	var userShells []shellData
	openedAt := make(map[string]time.Time)

	s.openShellsMutex.Lock()
	for shellId, shell := range s.openShells {
		if shell.labId == labId && shell.owner.UserId == authUser.UserId {
			userShells = append(userShells, shellData{
				Id:   shellId,
				Node: shell.node,
			})
			openedAt[shellId] = shell.openedAt
		}
	}
	s.openShellsMutex.Unlock()

	slices.SortFunc(userShells, func(a, b shellData) int {
		return openedAt[a.Id].Compare(openedAt[b.Id])
	})

	return userShells, nil
}

func (s *Service) OpenShellCommand(
	ctx context.Context,
	labId string,
	nodeName *string,
	cols *uint,
	rows *uint,
	authUser *auth.AuthenticatedUser,
) (string, error) {
	if nodeName == nil || cols == nil || rows == nil {
		return "", utils.ErrInvalidSocketRequest
	}

	node, targetInstanceName, err := s.instanceService.GetInstanceNode(
		ctx,
		&labId,
		nil,
		nil,
		nil,
		nodeName,
		nil,
		authUser,
	)
	if err != nil {
		return "", err
	}

	// Opening takes a while, so the user's slot is reserved before
	s.openShellsMutex.Lock()
	if s.userShellCounts[authUser.UserId] >= s.config.Shell.UserLimit {
		s.openShellsMutex.Unlock()
		return "", utils.ErrShellLimitReached
	}
	s.userShellCounts[authUser.UserId]++
	s.openShellsMutex.Unlock()

	shellSession, err := s.OpenShell(ctx, targetInstanceName, &node)
	if err != nil {
		s.openShellsMutex.Lock()
		s.releaseShellSlotLocked(authUser.UserId)
		s.openShellsMutex.Unlock()

		log.Error("Failed to open shell on node.", "node", node.ContainerId)
		return "", err
	}

	_ = shellSession.Resize(*cols, *rows)

	shellId := utils.GenerateUuid()

	// Only the user who opened the shell has access to it
	accessCheck := func(user *auth.AuthenticatedUser) bool {
		return user.UserId == authUser.UserId
	}

	dataNamespace := socket.CreateIONamespace[string, byte](
		s.socketManager,
		false,
		&socket.BacklogConfig{
			Capacity: s.config.Streaming.ClabLogBacklog,
			Kind:     utils.RingKindByte,
		},
		true,
		s.handleUserData(shellId),
		accessCheck,
		"shell", shellId,
	)

	shellConfig := &shellConfig{
		owner:         authUser,
		node:          *nodeName,
		labId:         labId,
		shellSession:  shellSession,
		openedAt:      time.Now(),
		dataNamespace: dataNamespace,
	}
	shellConfig.lastInteraction.Store(time.Now().Unix())

	// Registered before it runs, so a shell that ends right away is removed again instead of being added afterwards
	s.openShellsMutex.Lock()
	s.openShells[shellId] = shellConfig
	s.openShellsMutex.Unlock()

	go s.runShell(labId, *nodeName, shellSession, shellId, shellConfig, dataNamespace)

	return shellId, nil
}

func (s *Service) CloseShellCommand(shellId *string, authUser *auth.AuthenticatedUser) error {
	if shellId == nil {
		return utils.ErrInvalidSocketRequest
	}

	s.openShellsMutex.Lock()
	shell, hasShell := s.openShells[*shellId]
	s.openShellsMutex.Unlock()

	if !hasShell {
		return utils.ErrShellNotFound
	}

	// Compare by user ID rather than by pointer: the socket manager hands out a fresh
	// *AuthenticatedUser per connection, so the owner of a shell opened on an earlier
	// connection never matches by identity.
	if shell.owner.UserId != authUser.UserId {
		return utils.ErrNoAccessToShell
	}

	if !s.removeShell(*shellId) {
		// Closed meanwhile
		return utils.ErrShellNotFound
	}

	return s.closeShell(*shellId, shell, "shell was closed by the user")
}

// removeShell removes a shell from the open shells and reports whether it was still there. Only the caller that
// removed a shell closes it, so it is closed once.
func (s *Service) removeShell(shellId string) bool {
	s.openShellsMutex.Lock()
	defer s.openShellsMutex.Unlock()

	return s.removeShellLocked(shellId)
}

// removeShellLocked removes a shell and gives its slot back, reporting whether it was still open. openShellsMutex
// must be held.
func (s *Service) removeShellLocked(shellId string) bool {
	shell, ok := s.openShells[shellId]
	if !ok {
		return false
	}

	delete(s.openShells, shellId)
	s.releaseShellSlotLocked(shell.owner.UserId)

	return true
}

// releaseShellSlotLocked gives a slot of a user's shell limit back. openShellsMutex must be held.
func (s *Service) releaseShellSlotLocked(userId string) {
	s.userShellCounts[userId]--
	if s.userShellCounts[userId] <= 0 {
		delete(s.userShellCounts, userId)
	}
}

func (s *Service) ResizeShellCommand(
	shellId *string,
	cols *uint,
	rows *uint,
	authUser *auth.AuthenticatedUser,
) error {
	if shellId == nil || cols == nil || rows == nil {
		return utils.ErrInvalidSocketRequest
	}

	s.openShellsMutex.Lock()
	shell, hasShell := s.openShells[*shellId]
	s.openShellsMutex.Unlock()

	if !hasShell {
		return utils.ErrShellNotFound
	}

	// Compare by user ID rather than by pointer: the socket manager hands out a fresh
	// *AuthenticatedUser per connection, so the owner of a shell opened on an earlier
	// connection never matches by identity.
	if shell.owner.UserId != authUser.UserId {
		return utils.ErrNoAccessToShell
	}

	return shell.shellSession.Resize(*cols, *rows)
}

func (s *Service) runManager(ctx context.Context) {
	for {
		s.openShellsMutex.Lock()
		for shellId, shell := range s.openShells {
			if time.Now().Unix()-shell.lastInteraction.Load() > s.config.Shell.Timeout {
				if err := s.closeShell(shellId, shell, "shell was inactive for too long"); err != nil {
					log.Errorf("Failed to close shell: %s", err.Error())
				}

				s.removeShellLocked(shellId)
			}
		}
		s.openShellsMutex.Unlock()

		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) openSshSession(
	instanceName string,
	node *instance.InstanceNode,
) (deployment.ShellExecSession, error) {
	sshUsername, sshPassword := s.deviceService.SSHLogin(node.Kind)

	// A copy, since the default methods can have spare capacity that sessions opened at the same time would each
	// append their password into
	authMethods := slices.Clone(s.defaultSshAuth)
	if sshPassword != nil {
		authMethods = append(authMethods, ssh.Password(*sshPassword))
	}

	sshConfig := &ssh.ClientConfig{
		User:            sshUsername,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}

	// Some providers keep the connection open only as long as its context, so the context is only cancelled if the
	// session couldn't be opened in time
	ctx, cancel := context.WithCancel(context.Background())
	connectTimer := time.AfterFunc(sshConnectTimeout, cancel)
	isOpened := false
	defer func() {
		if !isOpened {
			cancel()
		}
	}()

	conn, err := s.deploymentProvider.DialNode(ctx, instanceName, node.Name, 22)
	if err != nil {
		return nil, err
	}

	// An unresponsive SSH server would otherwise keep the shell from opening until the connection times out
	_ = conn.SetDeadline(time.Now().Add(sshConnectTimeout))

	// The host here doesn't matter, we already have the connection
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, node.Name+":22", sshConfig)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	client := ssh.NewClient(sshConn, chans, reqs)

	session, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, err
	}

	err = session.RequestPty("xterm", 25, 110, ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	})

	if err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, err
	}

	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, err
	}

	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, err
	}

	if err = session.Shell(); err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, err
	}

	// The session was opened in time, so the connection now stays open for as long as the shell runs
	if !connectTimer.Stop() {
		_ = session.Close()
		_ = client.Close()
		return nil, context.DeadlineExceeded
	}
	_ = conn.SetDeadline(time.Time{})
	isOpened = true

	return &sshSession{
		Writer:  stdin,
		Reader:  stdout,
		session: session,
		client:  client,
	}, nil
}

func (s *Service) closeShell(shellId string, shell *shellConfig, reason string) error {
	// Notify the user that the shell has been closed
	s.controlNamespace.Send(shellControlData{
		LabId:   shell.labId,
		Node:    shell.node,
		ShellId: shellId,
		Command: ShellCommands.Close,
		Message: reason,
	})

	return shell.Close()
}

func (s *Service) handleUserData(
	shellId string,
) func(
	ctx context.Context,
	data *string,
	authUser *auth.AuthenticatedUser,
	onResponse func(response utils.OkResponse[any]),
	onError func(response utils.ErrorResponse),
) {
	return func(
		ctx context.Context,
		data *string,
		authUser *auth.AuthenticatedUser,
		onResponse func(response utils.OkResponse[any]),
		onError func(response utils.ErrorResponse),
	) {
		if data == nil {
			onError(utils.CreateSocketErrorResponse(utils.ErrInvalidSocketRequest))
			return
		}

		s.openShellsMutex.Lock()
		shell, hasShell := s.openShells[shellId]
		s.openShellsMutex.Unlock()

		if !hasShell {
			if onError != nil {
				onError(utils.CreateSocketErrorResponse(utils.ErrShellNotFound))
			}
			return
		}

		if shell.owner.UserId != authUser.UserId {
			onError(utils.CreateSocketErrorResponse(utils.ErrNoAccessToShell))
			return
		}

		shell.lastInteraction.Store(time.Now().Unix())

		_, err := shell.shellSession.Write(([]byte)(*data))
		if err != nil {
			log.Errorf("Failed to write shell data: %s", err.Error())
			if onError != nil {
				onError(utils.CreateSocketErrorResponse(err))
			}
		}
	}
}

func (s *Service) runShell(
	labId string,
	nodeName string,
	connection deployment.ShellExecSession,
	shellId string,
	shellConfig *shellConfig,
	dataNamespace *socket.IONamespace[string, byte],
) {
	var err error
	var n int

	buf := make([]byte, 1024)

	for {
		if n, err = connection.Read(buf); err == nil {
			dataNamespace.SendBulk(buf[:n])
			continue
		}

		// A shell that was closed elsewhere is already removed, its output ending is no news
		if !s.removeShell(shellId) {
			break
		}

		if !errors.Is(err, io.EOF) {
			s.controlNamespace.Send(shellControlData{
				LabId:   labId,
				Node:    nodeName,
				ShellId: shellId,
				Command: ShellCommands.Error,
				Message: err.Error(),
			})
		}

		_ = s.closeShell(shellId, shellConfig, "The connection has been terminated")
		break
	}
}

// Read and Write must delegate to the embedded reader and writer explicitly. Naming them after the
// embedded interface methods shadows those methods, so a bare s.Read / s.Write would recurse.
func (s *sshSession) Read(p []byte) (int, error) { return s.Reader.Read(p) }

func (s *sshSession) Write(p []byte) (int, error) {
	s.writeMutex.Lock()
	defer s.writeMutex.Unlock()

	return s.Writer.Write(p)
}

func (s *sshSession) Close() error {
	// The writer is the session's stdin pipe. Closing it signals EOF to the remote shell. A write that waits for
	// the remote holds the mutex, the EOF is skipped then and closing the client ends the write.
	if s.writeMutex.TryLock() {
		if stdin, ok := s.Writer.(io.Closer); ok {
			_ = stdin.Close()
		}
		s.writeMutex.Unlock()
	}

	_ = s.session.Close()

	return s.client.Close()
}

func (c *shellConfig) Close() error {
	c.dataNamespace.Release()

	return c.shellSession.Close()
}

func getSshKeyAuth() []ssh.AuthMethod {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Errorf("Failed to get home directory for SSH keys.")
		return []ssh.AuthMethod{}
	}

	keyFiles := []string{
		"id_rsa",
		"id_ed25519",
		"id_ecdsa",
		"id_dsa",
		"id_ecdsa_sk",
		"id_ed25519_sk",
	}

	var signers []ssh.AuthMethod
	for _, name := range keyFiles {
		path := filepath.Join(home, ".ssh", name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}

		signer, err := ssh.ParsePrivateKey(data)
		if err != nil {
			continue
		}

		signers = append(signers, ssh.PublicKeys(signer))
	}

	if len(signers) == 0 {
		log.Warnf("Failed to find any SSH keys on the system.")
	}

	return signers
}

func (s *sshSession) Resize(cols uint, rows uint) error {
	return s.session.WindowChange(int(rows), int(cols))
}
