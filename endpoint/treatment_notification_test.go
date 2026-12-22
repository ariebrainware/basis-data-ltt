package endpoint

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/queue"
	"github.com/ariebrainware/basis-data-ltt/queue/queuev1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

type recordingQueue struct {
	queuev1.UnimplementedQueueServiceServer
	reqs chan *queuev1.PublishNotificationRequest
}

func (q *recordingQueue) PublishNotification(_ context.Context, req *queuev1.PublishNotificationRequest) (*queuev1.PublishNotificationResponse, error) {
	q.reqs <- req
	return &queuev1.PublishNotificationResponse{JobId: req.GetJobId()}, nil
}

func startRecordingQueue(t *testing.T) *recordingQueue {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	q := &recordingQueue{reqs: make(chan *queuev1.PublishNotificationRequest, 10)}
	srv := grpc.NewServer()
	queuev1.RegisterQueueServiceServer(srv, q)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	require.NoError(t, queue.Init(lis.Addr().String(), "secret"))
	t.Cleanup(flushQueue)
	return q
}

func flushQueue() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	queue.Close(ctx)
}

func TestCreateTreatment_NotifiesTherapistOnce(t *testing.T) {
	r, db := setupTreatmentTest(t)
	q := startRecordingQueue(t)
	user, therapist, _ := createUserWithSession(db, t, CreateUserSessionOpts{
		RoleID: model.RoleTherapist, Email: "notify-therapist@test.com", CreateTherapist: true,
	})
	require.NoError(t, db.Create(&model.Pricing{TherapistID: therapist.ID, Price: 250000}).Error)
	_ = createPatientIfNotExists(db, t, "NOTIFY001", "notify@test.com")
	spec := requestSpec{method: http.MethodPost, registerPath: "/treatment", requestPath: "/treatment", handler: CreateTreatment,
		body: buildTreatmentRequest(TreatmentRequestOpts{PatientCode: "NOTIFY001", TherapistID: therapist.ID, Issues: "private issue"})}

	w, resp, err := doRequestWithHandler(r, spec)
	require.NoError(t, err)
	assertTreatmentSuccessResponse(t, w, resp)

	var created model.Treatment
	require.NoError(t, db.Where("patient_code = ?", "NOTIFY001").First(&created).Error)

	flushQueue()
	require.Len(t, q.reqs, 1)
	req := <-q.reqs
	assert.Equal(t, fmt.Sprint(user.ID), req.GetRecipientId())
	assert.Equal(t, "treatment.created", req.GetTemplateId())
	assert.Equal(t, map[string]string{
		"treatment_id": fmt.Sprint(created.ID), "treatment_date": created.TreatmentDate,
	}, req.GetPayload())
}

func TestCreateTreatment_NoNotification(t *testing.T) {
	r, db := setupTreatmentTest(t)
	q := startRecordingQueue(t)
	// This therapist has no user account.
	therapist := model.Therapist{FullName: "No Account", Email: "no-account@test.com"}
	require.NoError(t, db.Create(&therapist).Error)
	require.NoError(t, db.Create(&model.Pricing{TherapistID: therapist.ID, Price: 250000}).Error)
	_ = createPatientIfNotExists(db, t, "NOTIFY002", "notify2@test.com")

	post := func(code string) int {
		w, _, err := doRequestWithHandler(r, requestSpec{method: http.MethodPost, registerPath: "/treatment-" + code, requestPath: "/treatment-" + code, handler: CreateTreatment,
			body: buildTreatmentRequest(TreatmentRequestOpts{PatientCode: code, TherapistID: therapist.ID})})
		require.NoError(t, err)
		return w.Code
	}
	assert.Equal(t, http.StatusOK, post("NOTIFY002"))
	assert.Equal(t, http.StatusBadRequest, post("UNKNOWN")) // rolled back

	flushQueue()
	assert.Empty(t, q.reqs)
}
