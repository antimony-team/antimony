package topology

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"

	"github.com/antimony-team/antimony/server/src/utils"

	"github.com/antimony-team/antimony/server/src/domain/collection"
	"github.com/antimony-team/antimony/server/src/domain/user"
	"github.com/antimony-team/antimony/server/src/policy"
	"github.com/antimony-team/antimony/server/src/storage"
)

type Topology struct {
	gorm.Model
	UUID         string `gorm:"uniqueIndex;not null"`
	Name         string `gorm:"index:idx_topologies_collection_name,unique,priority:2,where:deleted_at IS NULL;not null"`
	Type         Type   `gorm:"not null"`
	SyncUrl      string
	Collection   collection.Collection
	CollectionID uint `gorm:"index:idx_topologies_collection_name,unique,priority:1;not null"`
	Creator      user.User
	CreatorID    uint `gorm:"not null"`

	// LastDeployFailed Indicating if the last deployment of this topology was successful or not.
	//
	// This field is set to true whenever a lab referencing this topology fails to deploy and set to false whenever
	// the deployment succeeds.
	LastDeployFailed bool `gorm:"default:false;not null"`
}

// Type says whether a topology's definition is a containerlab or a netlab topology. It decides how the definition is
// checked and how its labs are deployed. A topology keeps its type.
type Type string

const (
	containerlab Type = "containerlab"
	netlab       Type = "netlab"
)

var Types = struct {
	Containerlab Type
	Netlab       Type
}{
	Containerlab: containerlab,
	Netlab:       netlab,
}

func (t *Type) UnmarshalText(b []byte) error {
	parsed, err := utils.ParseEnum("topology type", string(b), containerlab, netlab)
	*t = parsed
	return err
}

// DefinitionFileName is the name of the source definition file of a topology of the type, both in the topology's
// directory and in the run directories of its labs.
func (t Type) DefinitionFileName() string {
	if t == Types.Netlab {
		return storage.NetlabTopologyFile
	}

	return storage.ClabTopologyFile
}

type TopologyIn struct {
	Type         Type    `json:"type"         binding:"required"`
	Definition   *string `json:"definition"   binding:"required"`
	Annotations  *string `json:"annotations"  binding:"required"`
	SyncUrl      *string `json:"syncUrl"      binding:"required"`
	CollectionId *string `json:"collectionId" binding:"required"`
}

type TopologyInPartial struct {
	Definition   *string `json:"definition"`
	Annotations  *string `json:"annotations"`
	SyncUrl      *string `json:"syncUrl"`
	CollectionId *string `json:"collectionId"`
}

type TopologyFull struct {
	ID               string
	Type             Type
	Definition       string
	Annotations      string
	SyncUrl          string
	Collection       collection.Collection
	Creator          user.User
	BindFiles        []BindFileFull
	LastDeployFailed bool
	PolicyFindings   []policy.Finding
}

// NetlabGenerateOut is what netlab create last generated for a netlab topology.
type NetlabGenerateOut struct {
	// OriginalDefinition is the original definition of the topology that netlab generated from.
	OriginalDefinition string `json:"originalDefinition"`

	// GeneratedClabTopology is the containerlab topology netlab generated, which a lab of the definition deploys.
	GeneratedClabTopology string `json:"generatedClabTopology"`

	// GeneratedNetlabTopology is netlab's transformed topology without netlab's defaults, as netlab wrote it to netlab.json.
	GeneratedNetlabTopology json.RawMessage `json:"generatedNetlabTopology" swaggertype:"object"`

	// GeneratedAt is when netlab generated the output.
	GeneratedAt time.Time `json:"generatedAt"`
}

type BindFile struct {
	gorm.Model
	UUID       string   `gorm:"uniqueIndex;not null"`
	FilePath   string   `gorm:"not null"`
	Topology   Topology `gorm:"not null"`
	TopologyID uint     `gorm:"not null"`
}

type BindFileFull struct {
	ID       string
	FilePath string
	Content  string
	Topology Topology
}

type BindFileIn struct {
	Content  *string `json:"content"  binding:"required"`
	FilePath *string `json:"filePath" binding:"required"`
}

type BindFileInPartial struct {
	Content  *string `json:"content"`
	FilePath *string `json:"filePath"`
}
