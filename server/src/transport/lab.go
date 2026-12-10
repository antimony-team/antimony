package transport

import (
	"time"

	"github.com/antimony-team/antimony/server/src/domain/lab"
	"github.com/antimony-team/antimony/server/src/domain/topology"
	"github.com/antimony-team/antimony/server/src/runtime/instance"
)

type LabOut struct {
	ID                  string        `json:"id"`
	Name                string        `json:"name"`
	StartTime           time.Time     `json:"startTime"`
	EndTime             *time.Time    `json:"endTime"`
	TopologyId          *string       `json:"topologyId"`
	CollectionId        string        `json:"collectionId"`
	Creator             UserOut       `json:"creator"`
	TopologyName        string        `json:"topologyName"`
	TopologyType        topology.Type `json:"topologyType"`
	TopologyDefinition  string        `json:"topologyDefinition"`
	TopologyAnnotations string        `json:"topologyAnnotations"`
	Instance            *InstanceOut  `json:"instance"            extensions:"x-nullable"`
}

func LabToOut(lab *lab.Lab, instance *instance.Instance) *LabOut {
	var instanceOut *InstanceOut
	if instance != nil {
		instanceOut = InstanceToOut(instance, lab.InstanceName)
	}

	var topologyId *string
	if lab.Topology.UUID != "" {
		topologyId = &lab.Topology.UUID
	}

	return &LabOut{
		ID:                  lab.UUID,
		Name:                lab.Name,
		StartTime:           lab.StartTime,
		EndTime:             lab.EndTime,
		TopologyId:          topologyId,
		CollectionId:        lab.Collection.UUID,
		Creator:             UserToOut(&lab.Creator),
		TopologyName:        lab.TopologyName,
		TopologyType:        lab.TopologyType,
		TopologyDefinition:  lab.TopologyDefinition,
		TopologyAnnotations: lab.TopologyAnnotations,
		Instance:            instanceOut,
	}
}
