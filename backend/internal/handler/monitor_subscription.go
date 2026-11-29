package handler

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ChannelMonitorV2Handler) monitorSubscriber(c *gin.Context) (*service.MonitorSubscriptionService, int64, bool) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "user not found in context")
		return nil, 0, false
	}
	svc := h.service.Subscriptions()
	if svc == nil {
		response.Error(c, 503, "monitor subscriptions unavailable")
		return nil, 0, false
	}
	return svc, subject.UserID, true
}
func (h *ChannelMonitorV2Handler) ListSubscriptions(c *gin.Context) {
	svc, uid, ok := h.monitorSubscriber(c)
	if !ok {
		return
	}
	out, err := svc.List(c.Request.Context(), uid)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, out)
}
func (h *ChannelMonitorV2Handler) SaveSubscription(c *gin.Context) {
	svc, uid, ok := h.monitorSubscriber(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("group_id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "invalid group")
		return
	}
	var input service.MonitorSubscriptionOptions
	if err := c.ShouldBindJSON(&input); err != nil {
		response.BadRequest(c, "invalid subscription")
		return
	}
	out, err := svc.Save(c.Request.Context(), uid, id, input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, out)
}
func (h *ChannelMonitorV2Handler) DeleteSubscription(c *gin.Context) {
	svc, uid, ok := h.monitorSubscriber(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("group_id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "invalid group")
		return
	}
	if err := svc.Delete(c.Request.Context(), uid, id); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}
