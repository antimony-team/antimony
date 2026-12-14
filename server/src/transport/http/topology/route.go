package topology

import (
	"github.com/gin-gonic/gin"

	"github.com/antimony-team/antimony/server/src/auth"
)

func RegisterRoutes(route *gin.Engine, handler *Handler, authManager *auth.Manager) {
	routes := route.Group("/topologies", authManager.AuthenticatorMiddleware())
	{
		routes.GET("", handler.Get)
		routes.POST("", handler.Create)
		routes.GET("/:topologyId", handler.GetByUuid)
		routes.PATCH("/:topologyId", handler.Update)
		routes.DELETE("/:topologyId", handler.Delete)

		routes.POST("/:topologyId/files", handler.CreateBindFile)
		routes.PATCH("/:topologyId/files/:fileId", handler.UpdateBindFile)
		routes.DELETE("/:topologyId/files/:fileId", handler.DeleteBindFile)

		routes.GET("/:topologyId/netlab/generated", handler.GetNetlabOutput)
		routes.POST("/:topologyId/netlab/generated", handler.GenerateNetlabOutput)
		routes.DELETE("/:topologyId/netlab/generated", handler.DeleteNetlabOutput)
	}
}
