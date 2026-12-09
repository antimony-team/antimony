package device

// DeviceConfig tells the editor how to name the interfaces of a containerlab kind
type DeviceConfig struct {
	Kind string `json:"kind"`

	// Interfaces name the same interfaces, new interfaces are named after the first one
	Interfaces []InterfacePattern `json:"interfaces"`
}

// InterfacePattern is a way to name the interfaces of a device; $ stands for the
// number of the interface, e.g., e1-$. Start is the number of the first interface.
type InterfacePattern struct {
	Pattern string `json:"pattern" yaml:"pattern"`
	Start   uint   `json:"start"   yaml:"start"`
}

// KindConfig holds the settings of a kind from the built-in kinds.yml and the admin's kinds.conf.yml
type KindConfig struct {
	Interfaces []InterfacePattern `yaml:"interfaces"`

	// SSHUsername and SSHPassword override containerlab's default login of the kind
	SSHUsername *string `yaml:"sshUsername"`
	SSHPassword *string `yaml:"sshPassword"`

	// SSHNamespace is the network namespace in the node that its SSH server runs in, if it's not the node's own
	SSHNamespace *string `yaml:"sshNamespace"`
}

// overriddenBy returns the config with every field the override sets replaced, lists as a whole
func (c KindConfig) overriddenBy(override KindConfig) KindConfig {
	if len(override.Interfaces) > 0 {
		c.Interfaces = override.Interfaces
	}
	if override.SSHUsername != nil {
		c.SSHUsername = override.SSHUsername
	}
	if override.SSHPassword != nil {
		c.SSHPassword = override.SSHPassword
	}
	if override.SSHNamespace != nil {
		c.SSHNamespace = override.SSHNamespace
	}

	return c
}
