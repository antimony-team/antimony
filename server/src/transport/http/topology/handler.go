package topology

import (
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"

	"github.com/antimony-team/antimony/server/src/auth"
	"github.com/antimony-team/antimony/server/src/domain/topology"
	"github.com/antimony-team/antimony/server/src/transport"
	"github.com/antimony-team/antimony/server/src/utils"
)

type Handler struct {
	service *topology.Service
}

func CreateHandler(service *topology.Service) *Handler {
	return &Handler{
		service: service,
	}
}

// @Summary	Get all topologies
// @Produce	json
// @Tags		topologies
// @Security	BasicAuth
// @Success	200	{object}	utils.OkResponse[[]transport.TopologyOut]
// @Failure	401	{object}	nil					"The user isn't authorized"
// @Failure	498	{object}	nil					"The provided access token is not valid"
// @Failure	403	{object}	utils.ErrorResponse	"Access to the resource was denied. Details in the request body."
// @Router		/topologies [get]
func (h *Handler) Get(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
	}

	topologiesFull, err := h.service.Get(ctx.Request.Context(), authUser)
	if err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	topologiesOut := lo.Map(topologiesFull, func(topology topology.TopologyFull, _ int) transport.TopologyOut {
		return *transport.TopologyToOut(&topology)
	})

	ctx.JSON(utils.CreateOkResponse(topologiesOut))
}

// @Summary	Get a specific topology by UUID
// @Produce	json
// @Tags		topologies
// @Security	BasicAuth
// @Success	200	{object}	utils.OkResponse[transport.TopologyOut]
// @Failure	401	{object}	nil					"The user isn't authorized"
// @Failure	498	{object}	nil					"The provided access token is not valid"
// @Failure	403	{object}	utils.ErrorResponse	"Access to the resource was denied. Details in the request body."
// @Failure	404	{object}	utils.ErrorResponse	"The requested topology was not found."
// @Router		/topologies/:topologyId [get]
func (h *Handler) GetByUuid(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
	}

	topologyFull, err := h.service.GetByUuid(ctx.Request.Context(), ctx.Param("topologyId"), authUser)
	if err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	ctx.JSON(utils.CreateOkResponse(*transport.TopologyToOut(topologyFull)))
}

// @Summary	Create a new topology
// @Accept		json
// @Produce	json
// @Tags		topologies
// @Security	BasicAuth
// @Success	200		{object}	utils.OkResponse[string]	"The ID of the newly created collection"
// @Failure	401		{object}	nil							"The user isn't authorized"
// @Failure	498		{object}	nil							"The provided access token is not valid"
// @Failure	403		{object}	utils.ErrorResponse			"Access to the resource was denied. Details in the request body."
// @Param		request	body		topology.TopologyIn			true	"The topology"
// @Router		/topologies [post]
func (h *Handler) Create(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
	}

	payload := topology.TopologyIn{}
	if err := ctx.Bind(&payload); err != nil {
		ctx.JSON(utils.CreateValidationError(err))
		return
	}

	result, err := h.service.Create(ctx.Request.Context(), payload, authUser)
	if err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	ctx.JSON(utils.CreateOkResponse(result))
}

// @Summary	Update an existing topology
// @Accept		json
// @Produce	json
// @Tags		topologies
// @Security	BasicAuth
// @Success	200		{object}	nil
// @Failure	401		{object}	nil					"The user isn't authorized"
// @Failure	498		{object}	nil					"The provided access token is not valid"
// @Failure	403		{object}	utils.ErrorResponse	"Access to the resource was denied. Details in the request body."
// @Failure	422		{object}	utils.ErrorResponse	"The request was invalid. Details in the response body."
// @Param		request	body		topology.TopologyInPartial	true	"A partial topology with updated values"
// @Param		id		path		string				true	"The ID of the topology to edit"
// @Router		/topologies/{id} [patch]
func (h *Handler) Update(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
	}

	payload := topology.TopologyInPartial{}
	if err := ctx.Bind(&payload); err != nil {
		ctx.JSON(utils.CreateValidationError(err))
		return
	}

	if err := h.service.Update(ctx.Request.Context(), payload, ctx.Param("topologyId"), authUser); err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	ctx.JSON(utils.CreateOkResponse[any](nil))
}

// @Summary	Delete an existing topology
// @Produce	json
// @Tags		topologies
// @Security	BasicAuth
// @Success	200	{object}	nil
// @Failure	401	{object}	nil					"The user isn't authorized"
// @Failure	498	{object}	nil					"The provided access token is not valid"
// @Failure	403	{object}	utils.ErrorResponse	"Access to the resource was denied. Details in the request body."
// @Failure	422	{object}	utils.ErrorResponse	"The request was invalid. Details in the response body."
// @Param		id	path		string				true	"The ID of the topology to delete"
// @Router		/topologies/{id} [delete]
func (h *Handler) Delete(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
	}

	if err := h.service.Delete(ctx.Request.Context(), ctx.Param("topologyId"), authUser); err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	ctx.JSON(utils.CreateOkResponse[any](nil))
}

// @Summary	Create a new bind file for a topology
// @Accept		json
// @Produce	json
// @Tags		bindFiles
// @Security	BasicAuth
// @Success	200			{object}	utils.OkResponse[string]	"The ID of the newly created file"
// @Failure	401			{object}	nil							"The user isn't authorized"
// @Failure	498			{object}	nil							"The provided access token is not valid"
// @Failure	403			{object}	utils.ErrorResponse			"Access to the resource was denied. Details in the request body."
// @Param		request		body		topology.BindFileIn			true	"The bind file"
// @Param		topologyId	path		string						true	"The ID of the topology the bind file should belong to"
// @Router		/topologies/{topologyId}/files [post]
func (h *Handler) CreateBindFile(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
	}

	payload := topology.BindFileIn{}
	if err := ctx.Bind(&payload); err != nil {
		ctx.JSON(utils.CreateValidationError(err))
		return
	}

	result, err := h.service.CreateBindFile(ctx.Request.Context(), ctx.Param("topologyId"), payload, authUser)
	if err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	ctx.JSON(utils.CreateOkResponse(result))
}

// @Summary	Update an existing bind file of a topology
// @Produce	json
// @Tags		bindFiles
// @Security	BasicAuth
// @Success	200			{object}	nil
// @Failure	401			{object}	nil					"The user isn't authorized"
// @Failure	498			{object}	nil					"The provided access token is not valid"
// @Failure	403			{object}	utils.ErrorResponse	"Access to the resource was denied. Details in the request body."
// @Failure	422			{object}	utils.ErrorResponse	"The request was invalid. Details in the response body."
// @Param		request		body		topology.BindFileInPartial	true	"A partial bind file with updated values"
// @Param		topologyId	path		string						true	"The ID of the topology the bind file belongs to"
// @Param		bindFileId	path		string						true	"The ID of the bind file to edit"
// @Router		/topologies/{topologyId}/files/{bindFileId} [patch]
func (h *Handler) UpdateBindFile(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
	}

	payload := topology.BindFileInPartial{}
	if err := ctx.Bind(&payload); err != nil {
		ctx.JSON(utils.CreateValidationError(err))
		return
	}

	if err := h.service.UpdateBindFile(
		ctx.Request.Context(),
		payload,
		ctx.Param("topologyId"),
		ctx.Param("fileId"),
		authUser,
	); err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	ctx.JSON(utils.CreateOkResponse[any](nil))
}

// @Summary	Delete an existing bind file of a topology
// @Produce	json
// @Tags		bindFiles
// @Security	BasicAuth
// @Success	200			{object}	nil
// @Failure	401			{object}	nil					"The user isn't authorized"
// @Failure	498			{object}	nil					"The provided access token is not valid"
// @Failure	403			{object}	utils.ErrorResponse	"Access to the resource was denied. Details in the request body."
// @Failure	422			{object}	utils.ErrorResponse	"The request was invalid. Details in the response body."
// @Param		topologyId	path		string				true	"The ID of the topology the bind file belongs to"
// @Param		bindFileId	path		string				true	"The ID of the bind file to delete"
// @Router		/topologies/{topologyId}/files/{bindFileId} [delete]
func (h *Handler) DeleteBindFile(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
	}

	if err := h.service.DeleteBindFile(
		ctx.Request.Context(),
		ctx.Param("topologyId"),
		ctx.Param("fileId"),
		authUser,
	); err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	ctx.JSON(utils.CreateOkResponse[any](nil))
}

// @Summary	Get the output netlab last generated for a netlab topology
// @Description	While netlab generates the output, the request waits for it.
// @Produce	json
// @Tags		topologies
// @Security	BasicAuth
// @Success	200			{object}	utils.OkResponse[topology.NetlabGenerateOut]	"The output, null if netlab hasn't generated any yet"
// @Failure	400			{object}	utils.ErrorResponse						"The topology isn't a netlab topology, or netlab isn't enabled."
// @Failure	401			{object}	nil										"The user isn't authorized"
// @Failure	498			{object}	nil										"The provided access token is not valid"
// @Failure	404			{object}	utils.ErrorResponse						"The requested topology was not found."
// @Param		topologyId	path		string									true	"The ID of the netlab topology"
// @Router		/topologies/{topologyId}/netlab/generated [get]
func (h *Handler) GetNetlabOutput(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
		return
	}

	output, found, err := h.service.GetNetlabOutput(ctx.Request.Context(), ctx.Param("topologyId"), authUser)
	if err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	if !found {
		ctx.JSON(utils.CreateOkResponse[*topology.NetlabGenerateOut](nil))
		return
	}

	ctx.JSON(utils.CreateOkResponse(output))
}

// @Summary	Run netlab create on the saved definition of a netlab topology
// @Description	netlab only runs if the definition or the files of the topology changed since it last generated the output, or
// @Description	if the server restarted since. Otherwise, that output is returned.
// @Description	If netlab fails, the error has netlab's output, and the output netlab generated before stays as it is.
// @Produce	json
// @Tags		topologies
// @Security	BasicAuth
// @Success	200			{object}	utils.OkResponse[topology.NetlabGenerateOut]
// @Failure	400			{object}	utils.ErrorResponse		"The topology isn't a netlab topology, netlab isn't enabled, or netlab failed on it."
// @Failure	401			{object}	nil						"The user isn't authorized"
// @Failure	498			{object}	nil						"The provided access token is not valid"
// @Failure	403			{object}	utils.ErrorResponse		"Access to the resource was denied. Details in the request body."
// @Param		topologyId	path		string					true	"The ID of the netlab topology"
// @Router		/topologies/{topologyId}/netlab/generated [post]
func (h *Handler) GenerateNetlabOutput(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
		return
	}

	output, err := h.service.GenerateNetlabOutput(ctx.Request.Context(), ctx.Param("topologyId"), authUser)
	if err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	ctx.JSON(utils.CreateOkResponse(output))
}

// @Summary	Delete what netlab generated from a netlab topology
// @Description	The next generation runs netlab again. Labs keep what netlab generated for them. Nothing happens if netlab hasn't
// @Description	generated anything yet.
// @Produce	json
// @Tags		topologies
// @Security	BasicAuth
// @Success	200			{object}	nil
// @Failure	400			{object}	utils.ErrorResponse	"The topology isn't a netlab topology, or netlab isn't enabled."
// @Failure	401			{object}	nil					"The user isn't authorized"
// @Failure	498			{object}	nil					"The provided access token is not valid"
// @Failure	403			{object}	utils.ErrorResponse	"Access to the resource was denied. Details in the request body."
// @Param		topologyId	path		string				true	"The ID of the netlab topology"
// @Router		/topologies/{topologyId}/netlab/generated [delete]
func (h *Handler) DeleteNetlabOutput(ctx *gin.Context) {
	authUser, ok := ctx.MustGet("authUser").(auth.AuthenticatedUser)
	if !ok {
		ctx.JSON(utils.CreateErrorResponse(utils.ErrAccessTokenInvalid))
		return
	}

	if err := h.service.DeleteNetlabOutput(ctx.Request.Context(), ctx.Param("topologyId"), authUser); err != nil {
		ctx.JSON(utils.CreateErrorResponse(err))
		return
	}

	ctx.JSON(utils.CreateOkResponse[any](nil))
}
