package queue

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/ariebrainware/basis-data-ltt/queue/queuev1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type fakeQueue struct {
	queuev1.UnimplementedQueueServiceServer
	mu    sync.Mutex
	errs  []error // returned in order, then success
	reqs  []*queuev1.PublishNotificationRequest
	auths []string
}

func (f *fakeQueue) PublishNotification(ctx context.Context, req *queuev1.PublishNotificationRequest) (*queuev1.PublishNotificationResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	f.auths = append(f.auths, metadata.ValueFromIncomingContext(ctx, "authorization")...)
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return nil, err
	}
	return &queuev1.PublishNotificationResponse{JobId: req.GetJobId()}, nil
}

func startQueue(t *testing.T, f *fakeQueue) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := grpc.NewServer()
	queuev1.RegisterQueueServiceServer(srv, f)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	old := retryDelays
	retryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { retryDelays = old })
	require.NoError(t, Init(lis.Addr().String(), "secret"))
}

func closeQueue() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	Close(ctx)
}

func TestNotify_Publishes(t *testing.T) {
	f := &fakeQueue{}
	startQueue(t, f)
	Notify(Notification{UserID: 7, TemplateID: "treatment.created", Payload: map[string]string{"treatment_id": "42"}})
	closeQueue() // waits for the pending job

	require.Len(t, f.reqs, 1)
	assert.Equal(t, "7", f.reqs[0].GetRecipientId())
	assert.Equal(t, "treatment.created", f.reqs[0].GetTemplateId())
	assert.Equal(t, "basis-data-ltt", f.reqs[0].GetSource())
	assert.NotEmpty(t, f.reqs[0].GetJobId())
	assert.Equal(t, []string{"Bearer secret"}, f.auths)
}

func TestNotify_RetriesWithSameJobID(t *testing.T) {
	f := &fakeQueue{errs: []error{status.Error(codes.Unavailable, "down")}}
	startQueue(t, f)
	Notify(Notification{UserID: 7, TemplateID: "x"})
	closeQueue()

	require.Len(t, f.reqs, 2)
	assert.Equal(t, f.reqs[0].GetJobId(), f.reqs[1].GetJobId())
}

func TestNotify_DoesNotRetryPermanentErrors(t *testing.T) {
	f := &fakeQueue{errs: []error{status.Error(codes.InvalidArgument, "bad")}}
	startQueue(t, f)
	Notify(Notification{UserID: 7, TemplateID: "x"})
	closeQueue()
	assert.Len(t, f.reqs, 1)
}

func TestInit(t *testing.T) {
	require.NoError(t, Init("", ""))
	assert.False(t, Enabled())
	Notify(Notification{UserID: 1}) // no-op when disabled
	assert.Error(t, Init("localhost:1", ""))
}

func TestClose_StopsWaitingAtDeadline(t *testing.T) {
	require.NoError(t, Init("127.0.0.1:1", "secret")) // nothing listens here
	Notify(Notification{UserID: 7, TemplateID: "x"})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	Close(ctx)
	assert.Less(t, time.Since(start), 2*time.Second)
}
