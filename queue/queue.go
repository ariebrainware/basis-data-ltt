// Package queue publishes notification jobs to ltt-queue through the ltt-grpc
// gateway.
//
// The generated client in queuev1 is a copy of gen/ltt/queue/v1 from
// https://github.com/ariebrainware/ltt-grpc. Do not edit it here.
package queue

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/ariebrainware/basis-data-ltt/queue/queuev1"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	source         = "basis-data-ltt"
	attemptTimeout = 5 * time.Second
	// maxPending bounds the goroutines that wait while ltt-queue is down.
	maxPending = 256
)

// retryDelays are the waits between attempts. They cover a broker restart.
var retryDelays = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second}

// Notification is a message for one user.
type Notification struct {
	UserID     uint
	TemplateID string
	// Payload holds template values. Use IDs, not health details or personal data.
	Payload map[string]string
}

// Client publishes notifications in the background.
type Client struct {
	conn    *grpc.ClientConn
	api     queuev1.QueueServiceClient
	token   string
	pending chan struct{}
	wg      sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
}

var (
	mu     sync.RWMutex
	active *Client
)

// Init sets up the client used by Notify. An empty addr leaves notifications
// off. It does not wait for the connection, so the API starts without ltt-queue.
func Init(addr, token string) error {
	if addr == "" {
		return nil
	}
	if token == "" {
		return fmt.Errorf("QUEUE_GRPC_TOKEN is required when QUEUE_GRPC_ADDR is set")
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("queue client: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	mu.Lock()
	active = &Client{
		conn: conn, api: queuev1.NewQueueServiceClient(conn), token: token,
		pending: make(chan struct{}, maxPending), ctx: ctx, cancel: cancel,
	}
	mu.Unlock()
	return nil
}

// Enabled reports whether notifications are published.
func Enabled() bool {
	mu.RLock()
	defer mu.RUnlock()
	return active != nil
}

// Notify publishes an in-app notification in the background. A failure is
// retried for a while and then logged; it never affects the caller.
func Notify(n Notification) {
	mu.RLock()
	defer mu.RUnlock()
	if active == nil {
		return
	}
	active.notify(n)
}

func (c *Client) notify(n Notification) {
	req := &queuev1.PublishNotificationRequest{
		JobId:       uuid.NewString(),
		Channel:     queuev1.NotificationChannel_NOTIFICATION_CHANNEL_INAPP,
		RecipientId: fmt.Sprint(n.UserID),
		TemplateId:  n.TemplateID,
		Payload:     n.Payload,
		Source:      source,
		OccurredAt:  timestamppb.Now(),
	}
	select {
	case c.pending <- struct{}{}:
	default:
		log.Printf("queue: dropped notification job_id=%s template=%s: too many pending", req.JobId, req.TemplateId)
		return
	}
	c.wg.Add(1)
	go func() {
		defer func() { <-c.pending; c.wg.Done() }()
		if err := c.publish(req); err != nil {
			log.Printf("queue: failed to publish notification job_id=%s template=%s: %v", req.JobId, req.TemplateId, err)
		}
	}()
}

// publish sends req, retrying temporary errors with the same job ID so the
// consumer can drop duplicates.
func (c *Client) publish(req *queuev1.PublishNotificationRequest) error {
	for attempt := 0; ; attempt++ {
		ctx, cancel := context.WithTimeout(c.ctx, attemptTimeout)
		_, err := c.api.PublishNotification(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+c.token), req)
		cancel()
		if err == nil {
			return nil
		}
		code := status.Code(err)
		if (code != codes.Unavailable && code != codes.DeadlineExceeded) || attempt >= len(retryDelays) {
			return err
		}
		select {
		case <-time.After(retryDelays[attempt]):
		case <-c.ctx.Done():
			return err
		}
	}
}

// Close waits for pending notifications until ctx ends, then disconnects.
func Close(ctx context.Context) {
	mu.Lock()
	c := active
	active = nil
	mu.Unlock()
	if c == nil {
		return
	}
	done := make(chan struct{})
	go func() { c.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	c.cancel()
	<-done
	_ = c.conn.Close()
}
