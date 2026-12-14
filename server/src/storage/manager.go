package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	cp "github.com/otiai10/copy"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/utils"
)

const (
	ClabTopologyFile   = "topology.clab.yaml"
	NetlabTopologyFile = "topology.yml"

	// ClabAnnotationsFile is the layout of a topology's graph in clab-ui's annotations format.
	ClabAnnotationsFile = "topology.clab.yaml.annotations.json"

	// NetlabJsonFile is netlab's transformed topology, which netlab create writes when it's asked to.
	NetlabJsonFile = "netlab.json"

	// NetlabTopologyOutputDirectory is the directory in a netlab topology's directory where netlab create runs for the
	// topology. It keeps what netlab last generated, and a copy of the definition netlab generated it from. Labs leave
	// it out when they copy the topology.
	NetlabTopologyOutputDirectory = ".netlab"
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
	err := cp.Copy(topologyStoragePath, labRunDirectoryPath, m.topologyCopyOptions(topologyStoragePath))
	if err != nil {
		log.Errorf("Failed to create run environment for lab: %s", err.Error())
		return "", err
	}

	return labRunDirectoryPath, nil
}

// GetLabFile returns the absolute path of a file in the lab's directory by file name
func (m *Manager) GetLabFile(labId string, definitionFileName string) string {
	return filepath.Join(m.runPath, labId, definitionFileName)
}

// ReadLabFile reads a file inside the lab's folder and returns its absolute path
func (m *Manager) ReadLabFile(labId string, fileName string, content *string) (string, error) {
	labFilePath := m.GetLabFile(labId, fileName)

	if err := m.read(labFilePath, content); err != nil {
		return "", err
	}

	return labFilePath, nil
}

func (m *Manager) DeleteLabEnvironment(labId string) error {
	return m.delete(filepath.Join(m.runPath, labId))
}

func (m *Manager) ReadTopology(
	topologyId string,
	definitionFile string,
	definition *string,
	annotations *string,
) error {
	if err := m.ReadTopologyFile(topologyId, definitionFile, definition); err != nil {
		return err
	}

	return m.ReadTopologyFile(topologyId, ClabAnnotationsFile, annotations)
}

func (m *Manager) WriteTopology(
	topologyId string,
	definitionFile string,
	definition *string,
	annotations *string,
) error {
	if definition != nil {
		if err := m.WriteTopologyFile(topologyId, definitionFile, *definition); err != nil {
			return err
		}
	}

	if annotations != nil {
		if err := m.WriteTopologyFile(topologyId, ClabAnnotationsFile, *annotations); err != nil {
			return err
		}
	}

	return nil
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

func (m *Manager) DeleteTopology(topologyId string) error {
	return m.delete(filepath.Join(m.storagePath, topologyId))
}

func (m *Manager) WriteLabTopology(
	labId string,
	definitionFile string,
	definition string,
) error {
	return m.write(filepath.Join(m.runPath, labId, definitionFile), definition)
}

// ReadTopologyFile reads a file that Antimony keeps in a topology's directory.
func (m *Manager) ReadTopologyFile(topologyId string, fileName string, content *string) error {
	return m.read(filepath.Join(m.storagePath, topologyId, fileName), content)
}

// WriteTopologyFile writes a file that Antimony keeps in a topology's directory.
func (m *Manager) WriteTopologyFile(topologyId string, fileName string, content string) error {
	return m.write(filepath.Join(m.storagePath, topologyId, fileName), content)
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

// HashNetlabInput hashes the files in a topology's directory that netlab create reads, which are all but the
// annotations and the output netlab generated.
func (m *Manager) HashNetlabInput(topologyId string) (string, error) {
	directory := filepath.Join(m.storagePath, topologyId)
	hash := sha256.New()

	err := filepath.WalkDir(directory, func(filePath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		relativePath, err := filepath.Rel(directory, filePath)
		if err != nil {
			return err
		}

		if entry.IsDir() {
			if relativePath == NetlabTopologyOutputDirectory {
				return filepath.SkipDir
			}
			return nil
		}

		if relativePath == ClabAnnotationsFile {
			return nil
		}

		content, err := os.ReadFile(filePath)
		if err != nil {
			return err
		}

		// The length keeps a file's content from passing for the path of the next one
		hash.Write([]byte(relativePath + "\x00" + strconv.Itoa(len(content)) + "\x00"))
		hash.Write(content)

		return nil
	})
	if err != nil {
		return "", err
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

// CreateNetlabOutputDirectory creates the directory where netlab create runs for a topology, if it doesn't exist yet,
// and returns its absolute path.
func (m *Manager) CreateNetlabOutputDirectory(topologyId string) (string, error) {
	directory := filepath.Join(m.storagePath, topologyId, NetlabTopologyOutputDirectory)
	if err := os.MkdirAll(directory, m.dirPerm); err != nil {
		return "", err
	}

	return directory, nil
}

// DeleteNetlabOutput deletes what netlab generated for a topology, if it generated anything.
func (m *Manager) DeleteNetlabOutput(topologyId string) error {
	return m.delete(filepath.Join(m.storagePath, topologyId, NetlabTopologyOutputDirectory))
}

// ReadNetlabOutput reads what netlab last generated for a topology.
// - The topology definition netlab used
// - The containerlab topology netlab generated
// - The netlab topology netlab generated
// - When netlab generated them, which is when the definition was written next to them, after netlab
//
// If netlab has not generated anything yet, fs.ErrNotExist will be returned.
func (m *Manager) ReadNetlabOutput(
	topologyId string,
	originalDefinition *string,
	generatedClabTopology *string,
	generatedNetlabJson *string,
	generatedAt *time.Time,
) error {
	directory := filepath.Join(m.storagePath, topologyId, NetlabTopologyOutputDirectory)

	if err := m.read(filepath.Join(directory, NetlabTopologyFile), originalDefinition); err != nil {
		return err
	}

	definitionInfo, err := os.Stat(filepath.Join(directory, NetlabTopologyFile))
	if err != nil {
		return err
	}
	*generatedAt = definitionInfo.ModTime()

	if err := m.read(filepath.Join(directory, ClabTopologyFile), generatedClabTopology); err != nil {
		return err
	}

	return m.read(filepath.Join(directory, NetlabJsonFile), generatedNetlabJson)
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

// topologyCopyOptions are the options to copy the directory of a topology without the output netlab generated for it.
func (m *Manager) topologyCopyOptions(topologyDirectory string) cp.Options {
	options := m.copyOptions
	options.Skip = func(_ os.FileInfo, src string, _ string) (bool, error) {
		return src == filepath.Join(topologyDirectory, NetlabTopologyOutputDirectory), nil
	}

	return options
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
	// containerlab's topology definition file, and the annotations file of both types of topology
	"topology.clab.yaml",
	"topology.clab.yaml.annotations.json",

	// netlab's topology definition file
	"topology.yml",

	// containerlab lab directory (clab-<lab name>/), holding lab state and the lab CA
	"clab-*",

	// containerlab topology templating
	"clab_templates",
	"topology.clab_vars.*",

	// the output Antimony keeps of what netlab generated for a netlab topology
	".netlab",

	// netlab state written by netlab generation
	"netlab.snapshot.pickle",
	"netlab.snapshot.yml",
	"netlab.lock",
	"netlab.status.yaml",
	"netlab.status.yaml.lock",

	// files and directories netlab create generates
	"netlab.json",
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
