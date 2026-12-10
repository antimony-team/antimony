package storage

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/charmbracelet/log"
	cp "github.com/otiai10/copy"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/utils"
)

const (
	ClabTopologyFile   = "topology.clab.yaml"
	NetlabTopologyFile = "topology.yml"
)

type Manager struct {
	storagePath    string
	runPath        string
	fileCache      map[string]string
	fileCacheMutex sync.Mutex
	copyOptions    cp.Options

	dirPerm  os.FileMode
	filePerm os.FileMode
}

func CreateManager(config *config.AntimonyConfig, isDevMode bool) *Manager {
	storagePath, err := filepath.Abs(config.FileSystem.Storage)
	if err != nil {
		log.Fatal("Storage directory path is invalid. Exiting.", "dir", config.FileSystem.Storage, "err", err.Error())
	}

	runPath, err := filepath.Abs(config.FileSystem.Run)
	if err != nil {
		log.Fatal("Run directory path is invalid. Exiting.", "dir", config.FileSystem.Run, "err", err.Error())
	}

	manager := &Manager{
		storagePath:    storagePath,
		runPath:        runPath,
		fileCache:      make(map[string]string),
		fileCacheMutex: sync.Mutex{},
		copyOptions: cp.Options{
			Sync: true,
		},
	}

	if isDevMode {
		manager.dirPerm = 0777
		manager.filePerm = 0666
	} else {
		manager.dirPerm = 0750
		manager.filePerm = 0640
	}

	manager.setupDirectories()

	return manager
}

// CreateLabEnvironment creates a run folder for a given topologyId and labId and copies all the files from the
// topology's storage directory. This function returns the absolute lab run directory path.
func (m *Manager) CreateLabEnvironment(
	topologyId string,
	labId string,
) (string, error) {
	topologyStoragePath := filepath.Join(m.storagePath, topologyId)
	labRunDirectoryPath := filepath.Join(m.runPath, labId)

	// Create the lab's run directory by copying the topology's storage folder
	if err := cp.Copy(topologyStoragePath, labRunDirectoryPath, m.copyOptions); err != nil {
		log.Errorf("Failed to create run environment for lab: %s", err.Error())
		return "", err
	}

	return labRunDirectoryPath, nil
}

func (m *Manager) GetLabEnvironment(labId string, definitionFileName string) (string, string, error) {
	labRunTopologyPath := m.GetLabTopologyDefinitionFile(labId, definitionFileName)

	var definitionString string
	if err := m.read(labRunTopologyPath, &definitionString); err != nil {
		return "", "", err
	}

	return labRunTopologyPath, definitionString, nil
}

func (m *Manager) GetLabTopologyDefinitionFile(labId string, definitionFileName string) string {
	return filepath.Join(m.runPath, labId, definitionFileName)
}

func (m *Manager) ReadTopology(
	topologyId string,
	definitionFile string,
	definition *string,
	annotations *string,
) error {
	if err := m.read(filepath.Join(m.storagePath, topologyId, definitionFile), definition); err != nil {
		return err
	}

	return m.read(m.getAnnotationFilePath(topologyId, definitionFile), annotations)
}

func (m *Manager) WriteTopology(
	topologyId string,
	definitionFile string,
	definition *string,
	annotations *string,
) error {
	if definition != nil {
		if err := m.write(filepath.Join(m.storagePath, topologyId, definitionFile), *definition); err != nil {
			return err
		}
	}

	if annotations != nil {
		if err := m.write(m.getAnnotationFilePath(topologyId, definitionFile), *annotations); err != nil {
			return err
		}
	}

	return nil
}

func (m *Manager) WriteLabTopology(
	labId string,
	definitionFile string,
	definition string,
) error {
	return m.write(filepath.Join(m.runPath, labId, definitionFile), definition)
}

func (m *Manager) ReadBindFile(topologyId string, filePath string, content *string) error {
	absolutePath, err := m.getBindFilePath(topologyId, filePath)
	if err != nil {
		return err
	}

	return m.read(absolutePath, content)
}

func (m *Manager) WriteBindFile(topologyId string, filePath string, content string) error {
	absolutePath, err := m.getBindFilePath(topologyId, filePath)
	if err != nil {
		return err
	}

	return m.write(absolutePath, content)
}

func (m *Manager) DeleteBindFile(topologyId string, filePath string) error {
	absolutePath, err := m.getBindFilePath(topologyId, filePath)
	if err != nil {
		return err
	}

	return m.delete(absolutePath)
}

func (m *Manager) GetTopologyDirectories() ([]string, error) {
	entries, err := os.ReadDir(m.storagePath)
	if err != nil {
		return nil, err
	}

	directories := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			directories = append(directories, entry.Name())
		}
	}

	return directories, nil
}

// DeleteTopology deletes a topology's directory with all of its files.
func (m *Manager) DeleteTopology(topologyId string) error {
	return m.delete(filepath.Join(m.storagePath, topologyId))
}

func (m *Manager) DeleteRunEnvironment(labId string) error {
	return m.delete(filepath.Join(m.runPath, labId))
}

func (m *Manager) setupDirectories() {
	if _, err := os.ReadDir(m.storagePath); err != nil || !isDirectoryWritable(m.storagePath) {
		log.Info("Storage directory not found. Creating.", "dir", m.storagePath)
		if err = os.MkdirAll(m.storagePath, m.dirPerm); err != nil {
			log.Fatal("Storage directory is not accessible. Exiting.", "dir", m.storagePath)
			return
		}
	}

	if _, err := os.ReadDir(m.runPath); err != nil || !isDirectoryWritable(m.runPath) {
		log.Info("Run directory not found. Creating.", "dir", m.runPath)
		if err = os.MkdirAll(m.runPath, m.dirPerm); err != nil {
			log.Fatal("Run directory is not accessible. Exiting.", "dir", m.runPath)
			return
		}
	}
}

// getAnnotationFilePath returns the absolute path of a topology's annotations, which are named after its definition file.
func (m *Manager) getAnnotationFilePath(topologyId string, definitionFile string) string {
	return filepath.Join(m.storagePath, topologyId, definitionFile+".annotations.json")
}

// getBindFilePath returns the absolute storage path for a normalized bind file in the topology.
func (m *Manager) getBindFilePath(topologyId string, filePath string) (string, error) {
	cleaned, err := normalizeBindFilePath(filePath)
	if err != nil {
		return "", err
	}

	return filepath.Join(m.storagePath, topologyId, cleaned), nil
}

// read reads a file in storage by absolute file path
func (m *Manager) read(absoluteFilePath string, content *string) error {
	if data, err := os.ReadFile(absoluteFilePath); err != nil {
		return err
	} else {
		*content = string(data)
	}

	return nil
}

// write writes a file in storage by absolute file path
func (m *Manager) write(absoluteFilePath string, content string) error {
	if _, err := os.ReadDir(filepath.Dir(absoluteFilePath)); err != nil {
		if err = os.MkdirAll(filepath.Dir(absoluteFilePath), m.dirPerm); err != nil {
			return utils.ErrFileStorage
		}
	}

	//nolint:gosec // We need this file to be accessible
	return os.WriteFile(absoluteFilePath, ([]byte)(content), m.filePerm)
}

// delete deletes a file in storage by absolute file path
func (m *Manager) delete(absolutePath string) error {
	if err := os.RemoveAll(absolutePath); err != nil {
		return err
	}

	return nil
}

// reservedBindFileNames are file and directory names that Antimony, containerlab, or netlab manage within a topology's
// directory. These names are reserved and bind files can't be named after them.
var reservedBindFileNames = []string{
	// Antimony definitions and annotations, of containerlab and netlab topologies
	"topology.clab.yaml",
	"topology.clab.yaml.annotations.json",
	"topology.yml",
	"topology.yml.annotations.json",

	// containerlab lab directory (clab-<lab name>/), holding lab state and the lab CA
	"clab-*",

	// containerlab topology templating
	"clab_templates",
	"topology.clab_vars.*",

	// netlab state written by netlab generation
	"netlab.snapshot.pickle",
	"netlab.snapshot.yml",
	"netlab.lock",
	"netlab.status.yaml",
	"netlab.status.yaml.lock",

	// files and directories netlab create generates
	"hosts.yml",
	"ansible.cfg",
	"group_vars",
	"host_vars",
	"node_files",
	"clab_files",

	// output directory of netlab collect
	"config",
}

// ValidateBindFilePath validates a client-supplied bind file path and returns its canonical form.
func ValidateBindFilePath(filePath string) (string, error) {
	cleaned, err := normalizeBindFilePath(filePath)
	if err != nil {
		return "", err
	}

	if err := checkReservedBindFilePath(cleaned); err != nil {
		return "", err
	}

	return cleaned, nil
}

func normalizeBindFilePath(filePath string) (string, error) {
	cleaned := filepath.Clean(filepath.ToSlash(filePath))

	if !filepath.IsLocal(cleaned) || cleaned == "." {
		return "", fmt.Errorf("%w: %q", utils.ErrInvalidBindFilePath, filePath)
	}

	return cleaned, nil
}

// checkReservedBindFilePath checks if the given file path conflicts with reserved file or directory names.
func checkReservedBindFilePath(filePath string) error {
	firstSegment, _, _ := strings.Cut(filePath, "/")
	firstSegment = strings.ToLower(firstSegment)

	for _, pattern := range reservedBindFileNames {
		if matched, _ := path.Match(pattern, firstSegment); matched {
			return fmt.Errorf("%w: %q is reserved", utils.ErrInvalidBindFilePath, filePath)
		}
	}

	return nil
}

func isDirectoryWritable(path string) bool {
	info, err := os.Stat(path)

	// TODO: Proper access check implementation
	return err == nil && info.IsDir() && info.Mode().Perm()&(1<<(uint(7))) != 0
}
