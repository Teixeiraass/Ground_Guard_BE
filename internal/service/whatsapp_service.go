package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"regexp"
	"strings"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/whatsapp"
)

const (
	whatsappCodeTTL         = 10 * time.Minute
	whatsappMaxCodeAttempts = 5
	whatsappSendTimeout     = 15 * time.Second
)

// whatsappAlertTypes are the alerts worth a WhatsApp message: something
// needs the user now. Routine ones stay in the app.
var whatsappAlertTypes = map[string]bool{
	NotificationTypeIrrigationFailure: true,
	NotificationTypeDeviceOffline:     true,
	NotificationTypeLowHumidity:       true,
	NotificationTypeBatteryLow:        true,
}

var e164 = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)

// NormalizePhone accepts a number as people type it. Without a country
// code a Brazilian number (10 or 11 digits with area code) is assumed.
func NormalizePhone(raw string) (string, error) {
	plus := strings.HasPrefix(strings.TrimSpace(raw), "+")
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, raw)
	phone := "+" + digits
	if !plus && (len(digits) == 10 || len(digits) == 11) {
		phone = "+55" + digits
	}
	if !e164.MatchString(phone) {
		return "", ErrInvalidPhone
	}
	return phone, nil
}

// WhatsappStatus is what the app shows on the channel's screen.
type WhatsappStatus struct {
	Available bool
	Phone     string
	Verified  bool
	Enabled   bool
	// CodePending: a code was sent and not used yet.
	CodePending bool
}

type WhatsappService interface {
	Status(ctx context.Context, userID int64) (WhatsappStatus, error)
	StartVerification(ctx context.Context, userID int64, phone string) (WhatsappStatus, error)
	Confirm(ctx context.Context, userID int64, code string) (WhatsappStatus, error)
	SetEnabled(ctx context.Context, userID int64, enabled bool) (WhatsappStatus, error)
	Remove(ctx context.Context, userID int64) error
}

type whatsappService struct {
	store  db.Store
	sender whatsapp.Sender
	now    func() time.Time
}

func NewWhatsappService(store db.Store, sender whatsapp.Sender) WhatsappService {
	if sender == nil {
		sender = whatsapp.NewNoop()
	}
	return &whatsappService{store: store, sender: sender, now: time.Now}
}

func (s *whatsappService) status(c db.WhatsappContact) WhatsappStatus {
	return WhatsappStatus{
		Available:   s.sender.Enabled(),
		Phone:       c.Phone,
		Verified:    c.VerifiedAt.Valid,
		Enabled:     c.Enabled && c.VerifiedAt.Valid,
		CodePending: c.CodeHash.Valid && c.CodeExpiresAt.Valid && c.CodeExpiresAt.Time.After(s.now()),
	}
}

func (s *whatsappService) Status(ctx context.Context, userID int64) (WhatsappStatus, error) {
	contact, err := s.store.GetWhatsappContact(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return WhatsappStatus{Available: s.sender.Enabled()}, nil
	}
	if err != nil {
		return WhatsappStatus{}, err
	}
	return s.status(contact), nil
}

func hashWhatsappCode(userID int64, code string) string {
	// Salted with the user: equal codes of two users hash differently.
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", userID, code)))
	return hex.EncodeToString(sum[:])
}

func newWhatsappCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// StartVerification saves the number and sends it a code. The number gets
// no alert until the code comes back.
func (s *whatsappService) StartVerification(ctx context.Context, userID int64, rawPhone string) (WhatsappStatus, error) {
	if !s.sender.Enabled() {
		return WhatsappStatus{}, ErrWhatsappUnavailable
	}
	phone, err := NormalizePhone(rawPhone)
	if err != nil {
		return WhatsappStatus{}, err
	}
	code, err := newWhatsappCode()
	if err != nil {
		return WhatsappStatus{}, err
	}
	contact, err := s.store.StartWhatsappVerification(ctx, db.StartWhatsappVerificationParams{
		UserID:        userID,
		Phone:         phone,
		CodeHash:      sql.NullString{String: hashWhatsappCode(userID, code), Valid: true},
		CodeExpiresAt: sql.NullTime{Time: s.now().Add(whatsappCodeTTL), Valid: true},
	})
	if err != nil {
		return WhatsappStatus{}, err
	}
	if err := s.sender.SendCode(ctx, phone, code); err != nil {
		log.Printf("whatsapp: code not sent to user %d: %v", userID, err)
		return WhatsappStatus{}, ErrWhatsappUnavailable
	}
	return s.status(contact), nil
}

func (s *whatsappService) Confirm(ctx context.Context, userID int64, code string) (WhatsappStatus, error) {
	contact, err := s.store.GetWhatsappContact(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return WhatsappStatus{}, ErrInvalidWhatsappCode
	}
	if err != nil {
		return WhatsappStatus{}, err
	}
	if !contact.CodeHash.Valid || !contact.CodeExpiresAt.Valid || !contact.CodeExpiresAt.Time.After(s.now()) ||
		contact.CodeAttempts >= whatsappMaxCodeAttempts {
		return WhatsappStatus{}, ErrInvalidWhatsappCode
	}
	want := contact.CodeHash.String
	got := hashWhatsappCode(userID, strings.TrimSpace(code))
	if subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
		// Counted, so six digits can't be guessed by trying them all.
		if _, err := s.store.IncrementWhatsappCodeAttempts(ctx, userID); err != nil {
			return WhatsappStatus{}, err
		}
		return WhatsappStatus{}, ErrInvalidWhatsappCode
	}
	confirmed, err := s.store.ConfirmWhatsappContact(ctx, userID)
	if err != nil {
		return WhatsappStatus{}, err
	}
	return s.status(confirmed), nil
}

func (s *whatsappService) SetEnabled(ctx context.Context, userID int64, enabled bool) (WhatsappStatus, error) {
	contact, err := s.store.SetWhatsappEnabled(ctx, db.SetWhatsappEnabledParams{UserID: userID, Enabled: enabled})
	if errors.Is(err, sql.ErrNoRows) {
		return WhatsappStatus{}, ErrWhatsappNotVerified
	}
	if err != nil {
		return WhatsappStatus{}, err
	}
	return s.status(contact), nil
}

func (s *whatsappService) Remove(ctx context.Context, userID int64) error {
	return s.store.DeleteWhatsappContact(ctx, userID)
}

// sendWhatsappAlert forwards a critical alert to the user's confirmed
// number. It runs detached from the request or worker that raised the
// alert: a slow provider must not hold them, and a failure only loses the
// WhatsApp copy (the alert is already in the app).
func sendWhatsappAlert(ctx context.Context, store db.Store, sender whatsapp.Sender, userID int64, notifType, title, body string) {
	if sender == nil || !sender.Enabled() || !whatsappAlertTypes[notifType] {
		return
	}
	contact, err := store.GetWhatsappContact(ctx, userID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("whatsapp: contact lookup failed for user %d: %v", userID, err)
		}
		return
	}
	if !contact.Enabled || !contact.VerifiedAt.Valid {
		return
	}
	go func() {
		sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), whatsappSendTimeout)
		defer cancel()
		if err := sender.SendAlert(sendCtx, contact.Phone, title, body); err != nil {
			log.Printf("whatsapp: alert not sent to user %d: %v", userID, err)
		}
	}()
}
