package endpoint

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/notification"
	"github.com/ariebrainware/basis-data-ltt/notification/notificationv1"
	"github.com/gin-gonic/gin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type notificationResponse struct {
	ID          string     `json:"id"`
	JobID       string     `json:"job_id"`
	RecipientID string     `json:"recipient_id"`
	Channel     string     `json:"channel"`
	TemplateID  string     `json:"template_id"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	ReadAt      *time.Time `json:"read_at,omitempty"`
}

func mapNotification(n *notificationv1.Notification) notificationResponse {
	res := notificationResponse{
		ID:          n.GetId(),
		JobID:       n.GetJobId(),
		RecipientID: n.GetRecipientId(),
		Channel:     n.GetChannel(),
		TemplateID:  n.GetTemplateId(),
		Title:       n.GetTitle(),
		Body:        n.GetBody(),
		Status:      n.GetStatus(),
	}
	if n.GetCreatedAt() != nil {
		res.CreatedAt = n.GetCreatedAt().AsTime()
	}
	if n.GetReadAt() != nil {
		t := n.GetReadAt().AsTime()
		res.ReadAt = &t
	}
	return res
}

func writeNotificationError(c *gin.Context, err error) {
	if errors.Is(err, notification.ErrDisabled) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "notification service is not configured"})
		return
	}
	switch status.Code(err) {
	case codes.NotFound:
		c.JSON(http.StatusNotFound, gin.H{"error": "notification not found"})
	case codes.InvalidArgument:
		c.JSON(http.StatusBadRequest, gin.H{"error": status.Convert(err).Message()})
	case codes.Unavailable, codes.DeadlineExceeded:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "notification service unavailable"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "notification request failed"})
	}
}

func recipientIDFromContext(c *gin.Context) (string, bool) {
	userID, ok := middleware.GetUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return "", false
	}
	return strconv.FormatUint(uint64(userID), 10), true
}

// ListNotifications returns the authenticated user's notifications via ltt-notification gRPC.
func ListNotifications(c *gin.Context) {
	recipientID, ok := recipientIDFromContext(c)
	if !ok {
		return
	}
	unreadOnly := c.Query("unread_only") == "true"
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))

	resp, err := notification.ListNotifications(c.Request.Context(), recipientID, unreadOnly, int32(limit), int32(offset))
	if err != nil {
		writeNotificationError(c, err)
		return
	}
	items := make([]notificationResponse, 0, len(resp.GetNotifications()))
	for _, n := range resp.GetNotifications() {
		items = append(items, mapNotification(n))
	}
	c.JSON(http.StatusOK, gin.H{
		"data":  items,
		"total": resp.GetTotal(),
	})
}

// GetUnreadNotificationCount returns the unread notification count for the authenticated user.
func GetUnreadNotificationCount(c *gin.Context) {
	recipientID, ok := recipientIDFromContext(c)
	if !ok {
		return
	}
	count, err := notification.GetUnreadCount(c.Request.Context(), recipientID)
	if err != nil {
		writeNotificationError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"count": count})
}

// MarkNotificationRead marks one notification as read for the authenticated user.
func MarkNotificationRead(c *gin.Context) {
	recipientID, ok := recipientIDFromContext(c)
	if !ok {
		return
	}
	n, err := notification.MarkNotificationRead(c.Request.Context(), c.Param("id"), recipientID)
	if err != nil {
		writeNotificationError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": mapNotification(n)})
}

// MarkAllNotificationsRead marks all unread notifications read for the authenticated user.
func MarkAllNotificationsRead(c *gin.Context) {
	recipientID, ok := recipientIDFromContext(c)
	if !ok {
		return
	}
	updated, err := notification.MarkAllNotificationsRead(c.Request.Context(), recipientID)
	if err != nil {
		writeNotificationError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"updated": updated})
}
