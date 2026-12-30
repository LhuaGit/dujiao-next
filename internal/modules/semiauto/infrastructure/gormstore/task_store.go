package gormstore

import (
	"errors"
	"time"

	"github.com/dujiao-next/internal/constants"
	semiautocontract "github.com/dujiao-next/internal/modules/semiauto/contract"
	semiautodomain "github.com/dujiao-next/internal/modules/semiauto/domain"

	"gorm.io/gorm"
)

// TaskStore 半自动直充关联任务 GORM 仓储。
type TaskStore struct {
	db *gorm.DB
}

var _ semiautocontract.TaskStore = (*TaskStore)(nil)

func NewTaskStore(db *gorm.DB) *TaskStore {
	return &TaskStore{db: db}
}

func (s *TaskStore) GetByID(id uint) (*semiautodomain.Task, error) {
	if id == 0 {
		return nil, nil
	}
	var row semiautodomain.Task
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (s *TaskStore) GetByOrderItem(orderID, orderItemID uint) (*semiautodomain.Task, error) {
	if orderID == 0 || orderItemID == 0 {
		return nil, nil
	}
	var row semiautodomain.Task
	if err := s.db.Where("order_id = ? AND order_item_id = ?", orderID, orderItemID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (s *TaskStore) ListByOrderIDs(orderIDs []uint) ([]semiautodomain.Task, error) {
	if len(orderIDs) == 0 {
		return []semiautodomain.Task{}, nil
	}
	var rows []semiautodomain.Task
	if err := s.db.
		Where("order_id IN ? OR parent_order_id IN ?", orderIDs, orderIDs).
		Order("id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *TaskStore) ListDueForPoll(now time.Time, limit int) ([]semiautodomain.Task, error) {
	if limit <= 0 {
		limit = 50
	}
	activeStatuses := []string{
		constants.SemiAutoTaskStatusAwaitingUpstreamPayment,
		constants.SemiAutoTaskStatusProcessing,
	}
	var rows []semiautodomain.Task
	if err := s.db.
		Where("status IN ? AND next_poll_at IS NOT NULL AND next_poll_at <= ?", activeStatuses, now).
		Order("next_poll_at ASC, id ASC").
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *TaskStore) Create(task *semiautodomain.Task) error {
	return s.db.Create(task).Error
}

func (s *TaskStore) UpdateFields(id uint, updates map[string]interface{}) error {
	if id == 0 || len(updates) == 0 {
		return nil
	}
	return s.db.Model(&semiautodomain.Task{}).Where("id = ?", id).Updates(updates).Error
}
