package service

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/whatsapp"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"
)

type fakeWhatsapp struct {
	mu     sync.Mutex
	codes  []string
	alerts []string
	sent   chan struct{}
}

func newFakeWhatsapp() *fakeWhatsapp { return &fakeWhatsapp{sent: make(chan struct{}, 10)} }

func (f *fakeWhatsapp) Enabled() bool { return true }
func (f *fakeWhatsapp) SendAlert(_ context.Context, phone, title, _ string) error {
	f.mu.Lock()
	f.alerts = append(f.alerts, phone+"|"+title)
	f.mu.Unlock()
	f.sent <- struct{}{}
	return nil
}
func (f *fakeWhatsapp) SendCode(_ context.Context, _ string, code string) error {
	f.mu.Lock()
	f.codes = append(f.codes, code)
	f.mu.Unlock()
	return nil
}

func TestNormalizePhone(t *testing.T) {
	for in, want := range map[string]string{
		"(11) 99999-8888":   "+5511999998888",
		"11 3333 4444":      "+551133334444",
		"+55 11 99999-8888": "+5511999998888",
		"+1 415 555 0100":   "+14155550100",
	} {
		got, err := NormalizePhone(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}
	for _, bad := range []string{"123", "abc", "+0 11 9999", "999999999999999999"} {
		_, err := NormalizePhone(bad)
		require.ErrorIs(t, err, ErrInvalidPhone, bad)
	}
}

func TestWhatsappUnavailableWithoutProvider(t *testing.T) {
	store := mockdb.NewMockStore(gomock.NewController(t))
	s := NewWhatsappService(store, whatsapp.NewNoop())
	_, err := s.StartVerification(context.Background(), 1, "+5511999998888")
	require.ErrorIs(t, err, ErrWhatsappUnavailable)

	store.EXPECT().GetWhatsappContact(gomock.Any(), int64(1)).Return(db.WhatsappContact{}, sql.ErrNoRows)
	status, err := s.Status(context.Background(), 1)
	require.NoError(t, err)
	require.False(t, status.Available)
}

func TestWhatsappVerificationFlow(t *testing.T) {
	const userID = int64(5)
	store := mockdb.NewMockStore(gomock.NewController(t))
	fake := newFakeWhatsapp()
	svc := NewWhatsappService(store, fake).(*whatsappService)
	now := time.Now()
	svc.now = func() time.Time { return now }

	var saved db.StartWhatsappVerificationParams
	store.EXPECT().StartWhatsappVerification(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.StartWhatsappVerificationParams) (db.WhatsappContact, error) {
			saved = arg
			return db.WhatsappContact{UserID: userID, Phone: arg.Phone, CodeHash: arg.CodeHash, CodeExpiresAt: arg.CodeExpiresAt}, nil
		})
	status, err := svc.StartVerification(context.Background(), userID, "(11) 99999-8888")
	require.NoError(t, err)
	require.True(t, status.CodePending)
	require.False(t, status.Enabled)
	require.Equal(t, "+5511999998888", saved.Phone)
	require.Len(t, fake.codes, 1)
	code := fake.codes[0]
	require.Len(t, code, 6)
	require.NotContains(t, saved.CodeHash.String, code)

	contact := db.WhatsappContact{UserID: userID, Phone: saved.Phone, CodeHash: saved.CodeHash, CodeExpiresAt: saved.CodeExpiresAt}

	// Wrong code: counted.
	store.EXPECT().GetWhatsappContact(gomock.Any(), userID).Return(contact, nil)
	store.EXPECT().IncrementWhatsappCodeAttempts(gomock.Any(), userID).Return(int32(1), nil)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	_, err = svc.Confirm(context.Background(), userID, wrong)
	require.ErrorIs(t, err, ErrInvalidWhatsappCode)

	// Right code: confirmed and on.
	store.EXPECT().GetWhatsappContact(gomock.Any(), userID).Return(contact, nil)
	store.EXPECT().ConfirmWhatsappContact(gomock.Any(), userID).Return(db.WhatsappContact{
		UserID: userID, Phone: saved.Phone, Enabled: true, VerifiedAt: sql.NullTime{Time: now, Valid: true},
	}, nil)
	status, err = svc.Confirm(context.Background(), userID, code)
	require.NoError(t, err)
	require.True(t, status.Verified)
	require.True(t, status.Enabled)
}

func TestWhatsappCodeRefusedAfterTooManyAttemptsOrExpiry(t *testing.T) {
	const userID = int64(5)
	store := mockdb.NewMockStore(gomock.NewController(t))
	svc := NewWhatsappService(store, newFakeWhatsapp()).(*whatsappService)
	now := time.Now()
	svc.now = func() time.Time { return now }
	hash := sql.NullString{String: hashWhatsappCode(userID, "123456"), Valid: true}

	store.EXPECT().GetWhatsappContact(gomock.Any(), userID).Return(db.WhatsappContact{
		CodeHash: hash, CodeExpiresAt: sql.NullTime{Time: now.Add(time.Minute), Valid: true}, CodeAttempts: whatsappMaxCodeAttempts,
	}, nil)
	_, err := svc.Confirm(context.Background(), userID, "123456")
	require.ErrorIs(t, err, ErrInvalidWhatsappCode, "even the right code after too many tries")

	store.EXPECT().GetWhatsappContact(gomock.Any(), userID).Return(db.WhatsappContact{
		CodeHash: hash, CodeExpiresAt: sql.NullTime{Time: now.Add(-time.Second), Valid: true},
	}, nil)
	_, err = svc.Confirm(context.Background(), userID, "123456")
	require.ErrorIs(t, err, ErrInvalidWhatsappCode)
}

func TestCriticalAlertsGoToConfirmedWhatsapp(t *testing.T) {
	const userID = int64(5)
	store := mockdb.NewMockStore(gomock.NewController(t))
	fake := newFakeWhatsapp()
	confirmed := db.WhatsappContact{UserID: userID, Phone: "+5511999998888", Enabled: true, VerifiedAt: sql.NullTime{Time: time.Now(), Valid: true}}

	store.EXPECT().GetWhatsappContact(gomock.Any(), userID).Return(confirmed, nil)
	sendWhatsappAlert(context.Background(), store, fake, userID, NotificationTypeDeviceOffline, "Sensor offline", "x")
	select {
	case <-fake.sent:
	case <-time.After(2 * time.Second):
		t.Fatal("alert not sent")
	}
	require.Equal(t, []string{"+5511999998888|Sensor offline"}, fake.alerts)

	// Routine notifications stay in the app: no lookup, no message.
	sendWhatsappAlert(context.Background(), store, fake, userID, NotificationTypeAutoIrrigationStart, "Irrigando", "x")

	// A number not confirmed (or paused) gets nothing.
	store.EXPECT().GetWhatsappContact(gomock.Any(), userID).Return(db.WhatsappContact{Phone: "+5511", Enabled: false}, nil)
	sendWhatsappAlert(context.Background(), store, fake, userID, NotificationTypeBatteryLow, "Bateria", "x")
	time.Sleep(50 * time.Millisecond)
	require.Len(t, fake.alerts, 1)
}
