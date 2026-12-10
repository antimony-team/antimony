package lab

import (
	"time"

	"gorm.io/gorm"

	"github.com/antimony-team/antimony/server/src/domain/collection"
	"github.com/antimony-team/antimony/server/src/domain/topology"
	"github.com/antimony-team/antimony/server/src/domain/user"
)

type Lab struct {
	gorm.Model
	UUID string `gorm:"uniqueIndex;not null"`
	// Name is unique among the non-deleted labs of a collection.
	Name string `gorm:"index:idx_labs_collection_name,unique,where:deleted_at IS NULL;not null"`

	StartTime time.Time  `gorm:"index;not null"`
	EndTime   *time.Time `gorm:"index"`

	// Topology is the topology the lab was created from. The lab deploys its own copy of it, so the topology can
	// change afterward or be in a different collection than the lab.
	Topology   topology.Topology
	TopologyID uint `gorm:"not null"`

	// Collection is the collection the lab belongs to. It is the topology's collection at the time the lab was
	// created and decides who can access the lab.
	Collection   collection.Collection
	CollectionID uint `gorm:"index:idx_labs_collection_name,unique,where:deleted_at IS NULL;not null"`
	Creator      user.User
	CreatorID    uint   `gorm:"not null"`
	InstanceName string `gorm:"uniqueIndex"`

	// MgmtIPv4 and MgmtIPv6 are the subnets of the lab's management network it got from the pool of the labs on
	// Docker. A family whose subnet the lab's topology sets itself, and every family of a lab on clabernetes, has none.
	// Deleting the lab frees them.
	MgmtIPv4 *string `gorm:"column:mgmt_ipv4;index:idx_labs_mgmt_ipv4,unique,where:deleted_at IS NULL"`
	MgmtIPv6 *string `gorm:"column:mgmt_ipv6;index:idx_labs_mgmt_ipv6,unique,where:deleted_at IS NULL"`

	// TopologyName is the name of the lab's topology that the user has picked.
	// Note: This is not necessarily the same as the name in TopologyDefinition, as the provider might change the
	// name there to keep topologies unique.
	TopologyName string `gorm:"not null"`

	// TopologyType is the type of the topology the lab was created from, which decides how the lab is deployed.
	TopologyType topology.Type `gorm:"not null"`

	// TopologyDefinition is the containerlab topology YAML the lab deploys. It is made when the lab is created, from
	// the topology's definition with the lab's instance name and management network, or by netlab for a netlab
	// topology.
	TopologyDefinition string `gorm:"not null"`

	// TopologyAnnotations is the topology annotations JSON of the lab. It is the topology's annotations at the time the
	// lab was created.
	TopologyAnnotations string `gorm:"not null"`
}

// BeforeSave stores the lab's times in UTC. SQLite keeps times as text in their offset and compares them as text,
// which only follows the instants when they all have the same offset.
func (l *Lab) BeforeSave(*gorm.DB) error {
	l.StartTime = l.StartTime.UTC()
	if l.EndTime != nil {
		l.EndTime = new(l.EndTime.UTC())
	}

	return nil
}

// LabIn is used to create a lab.
type LabIn struct {
	Name      *string    `json:"name"      binding:"required"`
	StartTime *time.Time `json:"startTime" binding:"required"`
	// EndTime is deliberately optional. A lab created without one runs indefinitely.
	EndTime    *time.Time `json:"endTime"`
	TopologyId *string    `json:"topologyId" binding:"required"`
}

// LabInPartial is used to update a lab.
type LabInPartial struct {
	Name      *string    `json:"name"`
	StartTime *time.Time `json:"startTime"`
	EndTime   *time.Time `json:"endTime"`

	// Indefinite is used to explicitly mark a lab as running indefinitely. As all fields in this struct are optional,
	// we can't rely on [LabInPartial.EndTime] being nil as marking the lab as running indefinitely.
	Indefinite *bool `json:"indefinite"`
}

// LabFilter represents a filter in a lab list request.
type LabFilter struct {
	Limit            int        `form:"limit"`
	Offset           int        `form:"offset"`
	SearchQuery      *string    `form:"searchQuery"`
	StartDate        *time.Time `form:"startDate"`
	EndDate          *time.Time `form:"endDate"`
	StateFilter      []int      `form:"stateFilter[]"`
	CollectionFilter []string   `form:"collectionFilter[]"`

	// MemberOf limits the labs to these collections when it isn't nil. It isn't read from the query, the service sets
	// it to the collections of a user who isn't an admin.
	MemberOf []string `form:"-"`
}
