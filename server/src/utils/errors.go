package utils

import (
	"errors"
	"fmt"
)

/*
 * Generic errors.
 */

var ErrAntimony = errors.New("the antimony server encountered an error. please check the logs")
var ErrProvider = errors.New("the provider subprocess encountered an error")

// ErrCaptureNotSupported is returned by providers that cannot attach to a node's interfaces.
//
// It wraps [ErrProvider] so it maps onto the existing provider error code rather than adding a new
// one to the socket contract.
var ErrCaptureNotSupported = fmt.Errorf(
	"%w: packet capture is not supported by this provider",
	ErrProvider,
)
var ErrDatabaseError = errors.New("the antimony database encountered an error. please check the logs")
var ErrFileStorage = errors.New("the antimony storage service encountered an error. please check the logs")
var ErrOpenIDError = errors.New("failed to authenticate via openid connect")

/*
 * Not found errors.
 */

var ErrUuidNotFound = errors.New("the specified uuid was not found")
var ErrNodeNotFound = errors.New("the specified node was not found")
var ErrShellNotFound = errors.New("the provided shell id does not exist")

/*
 * Input processing errors.
 */

var ErrLabRunning = errors.New("the lab is still running")
var ErrLabNameExists = errors.New("a lab with that name already exists in that collection")
var ErrInvalidLabName = errors.New("the name of the lab is invalid")
var ErrInvalidLabTime = errors.New("the lab can't end before it starts")
var ErrMgmtPoolExhausted = errors.New("no management network is left for the lab")
var ErrTopologyNameExists = errors.New("a topology with that name already exists in that collection")
var ErrInvalidTopologyName = errors.New("the name for the topology is invalid")
var ErrUnsafeTopology = errors.New("the topology contains unsafe features that the server rejected")
var ErrBindFileExists = errors.New("a file with that path already exists for that topology")
var ErrCollectionNameExists = errors.New("a collection with that name already exists")
var ErrInvalidCollectionName = errors.New("the name of the collection is invalid")
var ErrInvalidTopology = errors.New("the topology provided was invalid")
var ErrNotNetlabTopology = errors.New("the topology isn't a netlab topology")
var ErrNetlabDisabled = errors.New("netlab isn't enabled on this server")
var ErrInvalidBindFilePath = errors.New("the provided bind file path was invalid")

// NetlabCreateError is netlab create failing on a topology, whose output says why. It's an ErrInvalidTopology.
type NetlabCreateError struct {
	Output string
}

func (e *NetlabCreateError) Error() string {
	return fmt.Sprintf("%s: netlab create failed:\n%s", ErrInvalidTopology, e.Output)
}

func (e *NetlabCreateError) Unwrap() error {
	return ErrInvalidTopology
}

/*
 * Permission / Access errors.
 */

var ErrAdminAuthDisabledError = errors.New("authentication via admin login is disabled")
var ErrOpenIDAuthDisabledError = errors.New("authentication via openid is disabled")
var ErrDesktopAuthDisabledError = errors.New("authentication via desktop token is disabled")
var ErrInvalidCredentials = errors.New("the provided native credentials were invalid")
var ErrDesktopTokenInvalid = errors.New("the provided desktop token was invalid")
var ErrAccessTokenInvalid = errors.New("the provided access token was invalid")
var ErrUnauthorized = errors.New("the request was unauthorized")
var ErrForbidden = errors.New("access to the requested resource is forbidden")
var ErrNoAccessToLab = errors.New("access to the provided lab is not granted")
var ErrNoAccessToTopology = errors.New("access to the provided topology is not granted")
var ErrNoWriteAccessToLab = errors.New("write access to the provided lab is not granted")
var ErrNoWriteAccessToTopology = errors.New("write access to the provided topology is not granted")
var ErrNoWriteAccessToBindFile = errors.New("write access to the provided file is not granted")
var ErrNoWriteAccessToCollection = errors.New("write access to the provided collection is not granted")
var ErrNoDeployAccessToLab = errors.New("deploy access to the provided lab is not granted")
var ErrNoDestroyAccessToLab = errors.New("destroy access to the provided lab is not granted")
var ErrNoDeployAccessToCollection = errors.New("deploy access to the provided collection is not granted")
var ErrNoPermissionToCreateCollections = errors.New("permission to create collections is not granted")

/*
 * Socket-exclusive errors.
 */

var ErrLabNotFound = errors.New("the specified lab has not been found")
var ErrLabNotRunning = errors.New("the specified lab is not running")
var ErrShellLimitReached = errors.New("user shell limit reached")
var ErrNodeNotRunning = errors.New("the specified node is not running")
var ErrLabOperationInProgress = errors.New("lab is busy, try again once the current operation has finished")
var ErrInvalidNodeOperation = errors.New("the provided node operation was not allowed")
var ErrInvalidRuntimeCommand = errors.New("the provided runtime command was invalid")
var ErrNoAccessToShell = errors.New("access to the provided shell is not granted")
var ErrInvalidSocketRequest = errors.New("the socket request was invalid")
