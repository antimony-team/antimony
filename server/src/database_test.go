package main

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/antimony-team/antimony/server/src/domain/lab"
	"github.com/antimony-team/antimony/server/src/domain/topology"
)

// A database of an earlier version has topologies and labs without a topology type, which all are containerlab ones.
func TestAddTopologyTypes_UpgradesADatabaseWithoutTopologyTypes(t *testing.T) {
	db, err := gorm.Open(
		sqlite.Open(filepath.Join(t.TempDir(), "antimony.db")),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	require.NoError(t, err)

	require.NoError(t, db.AutoMigrate(&lab.Lab{}, &topology.Topology{}))
	require.NoError(t, db.Migrator().DropColumn(&topology.Topology{}, "type"))
	require.NoError(t, db.Migrator().DropColumn(&lab.Lab{}, "topology_type"))

	require.NoError(t, db.Exec(
		"INSERT INTO topologies (uuid, name, collection_id, creator_id) VALUES ('topology', 'topology', 1, 1)",
	).Error)
	require.NoError(t, db.Exec(
		"INSERT INTO labs (uuid, name, start_time, topology_id, collection_id, creator_id, "+
			"topology_name, topology_definition, topology_annotations) "+
			"VALUES ('lab', 'lab', CURRENT_TIMESTAMP, 1, 1, 1, 'topology', '', '')",
	).Error)

	require.NoError(t, addTopologyTypes(db))
	require.NoError(t, db.AutoMigrate(&lab.Lab{}, &topology.Topology{}))

	var savedTopology topology.Topology
	require.NoError(t, db.First(&savedTopology, "uuid = ?", "topology").Error)
	assert.Equal(t, topology.Types.Containerlab, savedTopology.Type)

	var savedLab lab.Lab
	require.NoError(t, db.First(&savedLab, "uuid = ?", "lab").Error)
	assert.Equal(t, topology.Types.Containerlab, savedLab.TopologyType)

	require.Error(t, db.Exec(
		"INSERT INTO topologies (uuid, name, collection_id, creator_id) VALUES ('untyped', 'untyped', 1, 1)",
	).Error, "a topology must get its type explicitly")

	require.NoError(t, addTopologyTypes(db), "a database with topology types is left as it is")
}
