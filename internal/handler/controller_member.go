package handler

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/internal/middleware"
	"github.com/Teixeiraass/ground_guard_be/internal/service"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func authUserID(ctx *gin.Context) int64 {
	return ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload).UserID
}

// uuidParams parses the named path parameters as UUIDs, answering 400 on
// the first that isn't one.
func uuidParams(ctx *gin.Context, names ...string) ([]uuid.UUID, bool) {
	ids := make([]uuid.UUID, 0, len(names))
	for _, name := range names {
		id, err := uuid.Parse(ctx.Param(name))
		if err != nil {
			ctx.JSON(http.StatusBadRequest, errorResponse(err))
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

func memberError(ctx *gin.Context, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows),
		errors.Is(err, service.ErrInviteNotFound),
		errors.Is(err, service.ErrMemberNotFound):
		ctx.JSON(http.StatusNotFound, errorResponse(err))
	case errors.Is(err, service.ErrDeviceNotOwned):
		ctx.JSON(http.StatusForbidden, errorResponse(err))
	case errors.Is(err, service.ErrInvalidMemberRole):
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
	case errors.Is(err, service.ErrInviteOwnController),
		errors.Is(err, service.ErrTooManyMembers),
		errors.Is(err, service.ErrTooManyInvites):
		ctx.JSON(http.StatusConflict, errorResponse(err))
	default:
		serverError(ctx, err)
	}
}

// CreateControllerInvite creates a one-time code that lets someone else
// join the property with the given role. Owner only.
// @Summary Convidar para a propriedade
// @Tags controller-members
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Param body body dto.CreateControllerInviteRequest true "Papel"
// @Success 201 {object} dto.ControllerInviteResponse
// @Router /controller-devices/{uuid}/invites [post]
func (server *Server) CreateControllerInvite(ctx *gin.Context) {
	ids, ok := uuidParams(ctx, "uuid")
	if !ok {
		return
	}
	var req dto.CreateControllerInviteRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	invite, err := server.MemberService.CreateInvite(ctx, authUserID(ctx), ids[0], req.Role)
	if err != nil {
		memberError(ctx, err)
		return
	}
	ctx.JSON(http.StatusCreated, dto.NewControllerInviteResponse(invite.ControllerInvite, invite.Code))
}

// ListControllerInvites lists the invites not used yet. Owner only.
// @Summary Listar convites abertos
// @Tags controller-members
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Success 200 {array} dto.ControllerInviteResponse
// @Router /controller-devices/{uuid}/invites [get]
func (server *Server) ListControllerInvites(ctx *gin.Context) {
	ids, ok := uuidParams(ctx, "uuid")
	if !ok {
		return
	}
	invites, err := server.MemberService.ListInvites(ctx, authUserID(ctx), ids[0])
	if err != nil {
		memberError(ctx, err)
		return
	}
	rsp := make([]dto.ControllerInviteResponse, 0, len(invites))
	for _, invite := range invites {
		rsp = append(rsp, dto.NewControllerInviteResponse(invite, ""))
	}
	ctx.JSON(http.StatusOK, rsp)
}

// RevokeControllerInvite cancels an invite not used yet. Owner only.
// @Summary Cancelar convite
// @Tags controller-members
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Param invite_uuid path string true "UUID do convite"
// @Success 204
// @Router /controller-devices/{uuid}/invites/{invite_uuid} [delete]
func (server *Server) RevokeControllerInvite(ctx *gin.Context) {
	ids, ok := uuidParams(ctx, "uuid", "invite_uuid")
	if !ok {
		return
	}
	if err := server.MemberService.RevokeInvite(ctx, authUserID(ctx), ids[0], ids[1]); err != nil {
		memberError(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}

// AcceptControllerInvite joins the property the code was created for.
// @Summary Entrar em uma propriedade com código
// @Tags controller-members
// @Security BearerAuth
// @Param body body dto.AcceptControllerInviteRequest true "Código"
// @Success 200 {object} dto.ControllerDeviceResponse
// @Router /controller-invites/accept [post]
func (server *Server) AcceptControllerInvite(ctx *gin.Context) {
	var req dto.AcceptControllerInviteRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	membership, err := server.MemberService.AcceptInvite(ctx, authUserID(ctx), req.Code)
	if err != nil {
		memberError(ctx, err)
		return
	}
	rsp := dto.NewControllerDeviceResponse(membership.Controller)
	rsp.Role = membership.Role
	ctx.JSON(http.StatusOK, rsp)
}

// ListControllerMembers lists who the property is shared with. Owner only.
// @Summary Listar membros
// @Tags controller-members
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Success 200 {array} dto.ControllerMemberResponse
// @Router /controller-devices/{uuid}/members [get]
func (server *Server) ListControllerMembers(ctx *gin.Context) {
	ids, ok := uuidParams(ctx, "uuid")
	if !ok {
		return
	}
	members, err := server.MemberService.ListMembers(ctx, authUserID(ctx), ids[0])
	if err != nil {
		memberError(ctx, err)
		return
	}
	rsp := make([]dto.ControllerMemberResponse, 0, len(members))
	for _, m := range members {
		rsp = append(rsp, dto.NewControllerMemberResponse(m))
	}
	ctx.JSON(http.StatusOK, rsp)
}

// UpdateControllerMember changes a member's role. Owner only.
// @Summary Alterar papel do membro
// @Tags controller-members
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Param user_uuid path string true "UUID do membro"
// @Param body body dto.UpdateControllerMemberRequest true "Papel"
// @Success 204
// @Router /controller-devices/{uuid}/members/{user_uuid} [put]
func (server *Server) UpdateControllerMember(ctx *gin.Context) {
	ids, ok := uuidParams(ctx, "uuid", "user_uuid")
	if !ok {
		return
	}
	var req dto.UpdateControllerMemberRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	if err := server.MemberService.UpdateMemberRole(ctx, authUserID(ctx), ids[0], ids[1], req.Role); err != nil {
		memberError(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}

// RemoveControllerMember takes a member off the property. Owner only.
// @Summary Remover membro
// @Tags controller-members
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Param user_uuid path string true "UUID do membro"
// @Success 204
// @Router /controller-devices/{uuid}/members/{user_uuid} [delete]
func (server *Server) RemoveControllerMember(ctx *gin.Context) {
	ids, ok := uuidParams(ctx, "uuid", "user_uuid")
	if !ok {
		return
	}
	if err := server.MemberService.RemoveMember(ctx, authUserID(ctx), ids[0], ids[1]); err != nil {
		memberError(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}

// LeaveController lets a member leave a property shared with them.
// @Summary Sair da propriedade
// @Tags controller-members
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Success 204
// @Router /controller-devices/{uuid}/membership [delete]
func (server *Server) LeaveController(ctx *gin.Context) {
	ids, ok := uuidParams(ctx, "uuid")
	if !ok {
		return
	}
	if err := server.MemberService.Leave(ctx, authUserID(ctx), ids[0]); err != nil {
		memberError(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}
