package gormstore

import (
	"errors"
	"strings"
	"time"

	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"

	"gorm.io/gorm"
)

type SessionStore struct {
	db *gorm.DB
}

var _ smsreceivecontract.SessionStore = (*SessionStore)(nil)

func NewSessionStore(db *gorm.DB) *SessionStore {
	return &SessionStore{db: db}
}

func (s *SessionStore) Create(session *smsreceivedomain.Session) error {
	return s.db.Create(session).Error
}

func (s *SessionStore) GetByID(id uint) (*smsreceivedomain.Session, error) {
	var session smsreceivedomain.Session
	err := s.db.Preload("Provider", "deleted_at IS NULL").
		Preload("Attempts", func(db *gorm.DB) *gorm.DB {
			return db.Order("sequence ASC, id ASC")
		}).
		Where("id = ? AND deleted_at IS NULL", id).
		First(&session).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &session, nil
}

func (s *SessionStore) GetByOrderID(orderID uint) (*smsreceivedomain.Session, error) {
	var session smsreceivedomain.Session
	err := s.db.Preload("Provider", "deleted_at IS NULL").
		Preload("Attempts", func(db *gorm.DB) *gorm.DB {
			return db.Order("sequence ASC, id ASC")
		}).
		Where("order_id = ? AND deleted_at IS NULL", orderID).
		First(&session).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &session, nil
}

func (s *SessionStore) ListByOrderIDs(orderIDs []uint) ([]smsreceivedomain.Session, error) {
	if len(orderIDs) == 0 {
		return []smsreceivedomain.Session{}, nil
	}
	var sessions []smsreceivedomain.Session
	err := s.db.Preload("Provider", "deleted_at IS NULL").
		Preload("Attempts", func(db *gorm.DB) *gorm.DB {
			return db.Order("sequence ASC, id ASC")
		}).
		Where("order_id IN ? AND deleted_at IS NULL", orderIDs).
		Order("id ASC").
		Find(&sessions).Error
	return sessions, err
}

func (s *SessionStore) List(filter smsreceivecontract.SessionListFilter) ([]smsreceivedomain.Session, int64, error) {
	query := s.db.Model(&smsreceivedomain.Session{}).Where("deleted_at IS NULL")
	if status := strings.TrimSpace(filter.Status); status != "" {
		query = query.Where("status = ?", status)
	}
	if orderNo := strings.TrimSpace(filter.OrderNo); orderNo != "" {
		query = query.Where("order_no LIKE ?", "%"+orderNo+"%")
	}
	if phone := strings.TrimSpace(filter.Phone); phone != "" {
		query = query.Where("current_phone LIKE ?", "%"+phone+"%")
	}
	if filter.ProviderID > 0 {
		query = query.Where("provider_id = ?", filter.ProviderID)
	}
	if filter.NeedsManualRefund != nil {
		query = query.Where("needs_manual_refund = ?", *filter.NeedsManualRefund)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if filter.Page > 0 && filter.PageSize > 0 {
		query = query.Offset((filter.Page - 1) * filter.PageSize).Limit(filter.PageSize)
	}
	var list []smsreceivedomain.Session
	if err := query.Preload("Provider", "deleted_at IS NULL").
		Order("id DESC").
		Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

func (s *SessionStore) TransitionStatus(id uint, fromStatuses []string, toStatus string, updates map[string]interface{}) (bool, error) {
	payload := make(map[string]interface{}, len(updates)+2)
	for k, v := range updates {
		payload[k] = v
	}
	payload["status"] = toStatus
	if _, exists := payload["updated_at"]; !exists {
		payload["updated_at"] = time.Now()
	}
	res := s.db.Model(&smsreceivedomain.Session{}).
		Where("id = ? AND deleted_at IS NULL AND status IN ?", id, fromStatuses).
		Updates(payload)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (s *SessionStore) UpdateFields(id uint, updates map[string]interface{}) error {
	payload := make(map[string]interface{}, len(updates)+1)
	for k, v := range updates {
		payload[k] = v
	}
	if _, exists := payload["updated_at"]; !exists {
		payload["updated_at"] = time.Now()
	}
	return s.db.Model(&smsreceivedomain.Session{}).
		Where("id = ? AND deleted_at IS NULL", id).
		Updates(payload).Error
}

func (s *SessionStore) CreateAttempt(attempt *smsreceivedomain.Attempt) error {
	return s.db.Create(attempt).Error
}

func (s *SessionStore) UpdateActiveAttempt(sessionID uint, handle string, updates map[string]interface{}) error {
	payload := make(map[string]interface{}, len(updates)+1)
	for k, v := range updates {
		payload[k] = v
	}
	if _, exists := payload["updated_at"]; !exists {
		payload["updated_at"] = time.Now()
	}
	query := s.db.Model(&smsreceivedomain.Attempt{}).
		Where("session_id = ?", sessionID)
	if strings.TrimSpace(handle) != "" {
		query = query.Where("remote_handle = ?", strings.TrimSpace(handle))
	}
	return query.Updates(payload).Error
}

func (s *SessionStore) ListAttempts(sessionID uint) ([]smsreceivedomain.Attempt, error) {
	var attempts []smsreceivedomain.Attempt
	err := s.db.Where("session_id = ?", sessionID).
		Order("sequence ASC, id ASC").
		Find(&attempts).Error
	return attempts, err
}
