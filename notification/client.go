// Package notification calls the ltt-notification microservice over gRPC.
//
// The generated client in notificationv1 is a copy of gen/ltt/notification/v1
// from ltt-notification. Do not edit it here.
package notification

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ariebrainware/basis-data-ltt/notification/notificationv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

const callTimeout = 5 * time.Second

// ErrDisabled is returned when NOTIFICATION_GRPC_ADDR is not configured.
var ErrDisabled = errors.New("notification service is disabled")

// Client calls ltt-notification over gRPC.
type Client struct {
	conn  *grpc.ClientConn
	api   notificationv1.NotificationServiceClient
	token string
}

var (
	mu     sync.RWMutex
	active *Client
)

// Init sets up the shared gRPC client for ltt-notification. An empty addr
// leaves notification read/update endpoints disabled without failing startup.
func Init(addr, token string) error {
	if addr == "" {
		return nil
	}
	if token == "" {
		return fmt.Errorf("NOTIFICATION_GRPC_TOKEN is required when NOTIFICATION_GRPC_ADDR is set")
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("notification client: %w", err)
	}
	mu.Lock()
	active = &Client{
		conn:  conn,
		api:   notificationv1.NewNotificationServiceClient(conn),
		token: token,
	}
	mu.Unlock()
	return nil
}

// Enabled reports whether the notification gRPC client is configured.
func Enabled() bool {
	mu.RLock()
	defer mu.RUnlock()
	return active != nil
}

func current() (*Client, error) {
	mu.RLock()
	defer mu.RUnlock()
	if active == nil {
		return nil, ErrDisabled
	}
	return active, nil
}

func (c *Client) authCtx(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, callTimeout)
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+c.token), cancel
}

// ListNotifications returns notifications for recipientID.
func ListNotifications(ctx context.Context, recipientID string, unreadOnly bool, limit, offset int32) (*notificationv1.ListNotificationsResponse, error) {
	c, err := current()
	if err != nil {
		return nil, err
	}
	rpcCtx, cancel := c.authCtx(ctx)
	defer cancel()
	return c.api.ListNotifications(rpcCtx, &notificationv1.ListNotificationsRequest{
		RecipientId: recipientID,
		UnreadOnly:  unreadOnly,
		Limit:       limit,
		Offset:      offset,
	})
}

// GetUnreadCount returns the unread notification count for recipientID.
func GetUnreadCount(ctx context.Context, recipientID string) (int64, error) {
	c, err := current()
	if err != nil {
		return 0, err
	}
	rpcCtx, cancel := c.authCtx(ctx)
	defer cancel()
	resp, err := c.api.GetUnreadCount(rpcCtx, &notificationv1.GetUnreadCountRequest{
		RecipientId: recipientID,
	})
	if err != nil {
		return 0, err
	}
	return resp.GetCount(), nil
}

// MarkNotificationRead marks one notification as read for recipientID.
func MarkNotificationRead(ctx context.Context, id, recipientID string) (*notificationv1.Notification, error) {
	c, err := current()
	if err != nil {
		return nil, err
	}
	rpcCtx, cancel := c.authCtx(ctx)
	defer cancel()
	resp, err := c.api.MarkNotificationRead(rpcCtx, &notificationv1.MarkNotificationReadRequest{
		Id:          id,
		RecipientId: recipientID,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetNotification(), nil
}

// MarkAllNotificationsRead marks all unread notifications read for recipientID.
func MarkAllNotificationsRead(ctx context.Context, recipientID string) (int64, error) {
	c, err := current()
	if err != nil {
		return 0, err
	}
	rpcCtx, cancel := c.authCtx(ctx)
	defer cancel()
	resp, err := c.api.MarkAllNotificationsRead(rpcCtx, &notificationv1.MarkAllNotificationsReadRequest{
		RecipientId: recipientID,
	})
	if err != nil {
		return 0, err
	}
	return resp.GetUpdated(), nil
}

// Close disconnects the notification gRPC client.
func Close() {
	mu.Lock()
	c := active
	active = nil
	mu.Unlock()
	if c != nil {
		_ = c.conn.Close()
	}
}
