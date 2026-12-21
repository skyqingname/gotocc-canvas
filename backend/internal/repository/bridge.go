package repository

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"yingce/backend/internal/bridge"
	"yingce/backend/internal/model"
)

func (r *Repository) CreateBridgePairing(session *model.BridgePairingSession) error {
	return r.db.Create(session).Error
}

func (r *Repository) CountRecentBridgePairings(ipHash string, since time.Time) (int64, error) {
	var count int64
	err := r.db.Model(&model.BridgePairingSession{}).
		Where("remote_ip_hash = ? AND created_at >= ?", ipHash, since).
		Count(&count).Error
	return count, err
}

func (r *Repository) BridgePairingByUserCodeHash(hash string) (*model.BridgePairingSession, error) {
	var row model.BridgePairingSession
	if err := r.db.First(&row, "user_code_hash = ?", hash).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) BridgePairingByDeviceCodeHash(hash string) (*model.BridgePairingSession, error) {
	var row model.BridgePairingSession
	if err := r.db.First(&row, "device_code_hash = ?", hash).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) SaveBridgePairing(session *model.BridgePairingSession) error {
	return r.db.Save(session).Error
}

func (r *Repository) UpsertBridgeDevice(device *model.BridgeDevice) error {
	return r.db.Save(device).Error
}

func (r *Repository) BridgeDeviceByID(id string) (*model.BridgeDevice, error) {
	var row model.BridgeDevice
	if err := r.db.First(&row, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) BridgeDeviceForUser(userID, id string) (*model.BridgeDevice, error) {
	var row model.BridgeDevice
	if err := r.db.First(&row, "id = ? AND user_id = ?", id, userID).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) BridgeDeviceByUserAndInstance(userID, instanceID string) (*model.BridgeDevice, error) {
	var row model.BridgeDevice
	if err := r.db.First(&row, "user_id = ? AND device_instance_id = ?", userID, instanceID).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) BridgeDeviceByAccessTokenHash(hash string) (*model.BridgeDevice, error) {
	var row model.BridgeDevice
	if err := r.db.First(&row, "access_token_hash = ?", hash).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) BridgeDevicesForUser(userID string) ([]model.BridgeDevice, error) {
	var rows []model.BridgeDevice
	err := r.db.Where("user_id = ?", userID).Order("status ASC, updated_at DESC").Find(&rows).Error
	return rows, err
}

func (r *Repository) CountActiveBridgeDevicesForUser(userID string) (int64, error) {
	var count int64
	err := r.db.Model(&model.BridgeDevice{}).
		Where("user_id = ? AND status = ?", userID, "active").
		Count(&count).Error
	return count, err
}

func (r *Repository) UpdateBridgeDeviceFields(id string, fields map[string]any) error {
	return r.db.Model(&model.BridgeDevice{}).Where("id = ?", id).Updates(fields).Error
}

func (r *Repository) BumpBridgeDeviceEpoch(id string, now time.Time) (int64, error) {
	var epoch int64
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var dev model.BridgeDevice
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&dev, "id = ?", id).Error; err != nil {
			return err
		}
		if dev.Status != bridge.DeviceStatusActive {
			return errors.New("device revoked")
		}
		epoch = dev.ConnectionEpoch + 1
		return tx.Model(&model.BridgeDevice{}).Where("id = ?", id).Updates(map[string]any{
			"connection_epoch": epoch,
			"last_seen_at":     now,
			"updated_at":       now,
		}).Error
	})
	return epoch, err
}

func (r *Repository) SaveBridgeCapabilitySnapshot(snap *model.BridgeCapabilitySnapshot) (int64, error) {
	var rev int64
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var dev model.BridgeDevice
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&dev, "id = ?", snap.DeviceID).Error; err != nil {
			return err
		}
		rev = dev.CapabilityRevision + 1
		snap.Revision = rev
		if err := tx.Create(snap).Error; err != nil {
			return err
		}
		return tx.Model(&model.BridgeDevice{}).Where("id = ?", dev.ID).Updates(map[string]any{
			"capability_revision": rev,
			"grant_revision":      snap.GrantRevision,
			"last_seen_at":        snap.ObservedAt,
			"updated_at":          snap.ObservedAt,
		}).Error
	})
	return rev, err
}

func (r *Repository) LatestBridgeCapabilitySnapshot(userID, deviceID string) (*model.BridgeCapabilitySnapshot, error) {
	var row model.BridgeCapabilitySnapshot
	err := r.db.Where("user_id = ? AND device_id = ?", userID, deviceID).Order("revision DESC").First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) BridgeJobForUser(userID, jobID string) (*model.BridgeJob, error) {
	var row model.BridgeJob
	if err := r.db.First(&row, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) BridgeJobByOperation(userID, operationID string) (*model.BridgeJob, error) {
	var row model.BridgeJob
	if err := r.db.First(&row, "user_id = ? AND operation_id = ?", userID, operationID).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) BridgeJobsForUser(userID, deviceID string, limit int) ([]model.BridgeJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	q := r.db.Where("user_id = ?", userID)
	if deviceID != "" {
		q = q.Where("device_id = ?", deviceID)
	}
	var rows []model.BridgeJob
	err := q.Order("created_at DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *Repository) BridgeJobAttemptByID(attemptID string) (*model.BridgeJobAttempt, error) {
	var row model.BridgeJobAttempt
	if err := r.db.First(&row, "id = ?", attemptID).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) BridgeJobAttemptsForJob(userID, jobID string) ([]model.BridgeJobAttempt, error) {
	var rows []model.BridgeJobAttempt
	err := r.db.Where("user_id = ? AND job_id = ?", userID, jobID).Order("attempt_generation DESC").Find(&rows).Error
	return rows, err
}

var (
	ErrBridgeDeviceRevoked = errors.New("bridge device revoked")
	ErrBridgeDevicePaused  = errors.New("bridge device paused")
)

func (r *Repository) CreateBridgeJobWithOutbox(job *model.BridgeJob, attempt *model.BridgeJobAttempt, outbox *model.BridgeControlOutbox, eventType string, eventPayload any) error {
	return r.createBridgeJobWithOutbox(job, attempt, outbox, eventType, eventPayload, "")
}

func (r *Repository) CreateBridgeJobWithOutboxAndGrant(job *model.BridgeJob, attempt *model.BridgeJobAttempt, outbox *model.BridgeControlOutbox, eventType string, eventPayload any, grantID string) error {
	return r.createBridgeJobWithOutbox(job, attempt, outbox, eventType, eventPayload, grantID)
}

func (r *Repository) createBridgeJobWithOutbox(job *model.BridgeJob, attempt *model.BridgeJobAttempt, outbox *model.BridgeControlOutbox, eventType string, eventPayload any, grantID string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var dev model.BridgeDevice
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&dev, "id = ?", job.DeviceID).Error; err != nil {
			return err
		}
		if dev.Status != "active" {
			return ErrBridgeDeviceRevoked
		}
		if dev.Paused {
			return ErrBridgeDevicePaused
		}
		if outbox != nil {
			maxConc := dev.MaxConcurrency
			if maxConc <= 0 {
				maxConc = 2
			}
			var activeCount int64
			if err := tx.Model(&model.BridgeJob{}).
				Where("device_id = ? AND execution_phase IN ?", job.DeviceID, []string{
					bridge.PhaseOffered, bridge.PhasePrepared, bridge.PhaseAwaitingLocalElevation, bridge.PhaseStartAuthorized,
					bridge.PhaseStarting, bridge.PhaseSubmitted, bridge.PhaseRunning,
				}).Count(&activeCount).Error; err != nil {
				return err
			}
			if activeCount >= int64(maxConc) {
				job.ExecutionPhase = bridge.PhaseQueued
				attempt.ExecutionPhase = bridge.PhaseQueued
				outbox = nil
				eventType = "job_queued"
				if payload, ok := eventPayload.(map[string]any); ok {
					payload["queued"] = true
				}
			} else {
				job.ExecutionPhase = bridge.PhaseOffered
				attempt.ExecutionPhase = bridge.PhaseOffered
			}
		}
		if grantID != "" {
			// Evaluate expiry after locking the grant so a lock wait cannot consume
			// a grant that expired while this transaction was blocked.
			var grant model.BridgeSessionGrant
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&grant, "id = ?", grantID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrBridgeSessionGrantUnavailable
				}
				return err
			}
			when := time.Now().UTC()
			if grant.RevokedAt != nil || !grant.ExpiresAt.After(when) || grant.UsedJobs >= grant.MaxJobs {
				return ErrBridgeSessionGrantUnavailable
			}
			if err := tx.Model(&model.BridgeSessionGrant{}).Where("id = ?", grantID).Updates(map[string]any{
				"used_jobs":  gorm.Expr("used_jobs + 1"),
				"updated_at": when,
			}).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(job).Error; err != nil {
			return err
		}
		if err := tx.Create(attempt).Error; err != nil {
			return err
		}
		if outbox != nil {
			if err := tx.Create(outbox).Error; err != nil {
				return err
			}
		}
		return appendBridgeJobEventTx(tx, job.ID, job.UserID, attempt.ID, eventType, eventPayload, job.CreatedAt)
	})
}

func (r *Repository) AppendBridgeJobEvent(jobID, userID, attemptID, eventType string, payload any, now time.Time) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return appendBridgeJobEventTx(tx, jobID, userID, attemptID, eventType, payload, now)
	})
}

func appendBridgeJobEventTx(tx *gorm.DB, jobID, userID, attemptID, eventType string, payload any, now time.Time) error {
	var job model.BridgeJob
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "event_seq").First(&job, "id = ?", jobID).Error; err != nil {
		return err
	}
	seq := job.EventSeq + 1
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := tx.Create(&model.BridgeJobEvent{
		JobID:     jobID,
		Sequence:  seq,
		UserID:    userID,
		AttemptID: attemptID,
		EventType: eventType,
		EventJSON: string(raw),
		CreatedAt: now,
	}).Error; err != nil {
		return err
	}
	return tx.Model(&model.BridgeJob{}).Where("id = ?", jobID).Updates(map[string]any{
		"event_seq":  seq,
		"updated_at": now,
	}).Error
}

func (r *Repository) BridgeJobEventsAfter(userID, jobID string, after int64, limit int) ([]model.BridgeJobEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var rows []model.BridgeJobEvent
	err := r.db.Where("user_id = ? AND job_id = ? AND sequence > ?", userID, jobID, after).
		Order("sequence ASC").Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *Repository) PendingBridgeOutbox(deviceID string, limit int) ([]model.BridgeControlOutbox, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var rows []model.BridgeControlOutbox
	err := r.db.Where("device_id = ? AND acknowledged_at IS NULL", deviceID).
		Order("created_at ASC").Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *Repository) PendingBridgeOutboxDevices(limit int) ([]string, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var ids []string
	err := r.db.Model(&model.BridgeControlOutbox{}).
		Distinct("device_id").
		Where("acknowledged_at IS NULL").
		Limit(limit).
		Pluck("device_id", &ids).Error
	return ids, err
}

func (r *Repository) MarkBridgeOutboxDelivered(id, deviceID string, now time.Time) error {
	return r.db.Model(&model.BridgeControlOutbox{}).Where("id = ? AND device_id = ?", id, deviceID).Updates(map[string]any{
		"delivered_at": now,
		"attempts":     gorm.Expr("attempts + 1"),
	}).Error
}

func (r *Repository) AckBridgeCancel(id, deviceID string, now time.Time) error {
	return r.db.Model(&model.BridgeControlOutbox{}).
		Where("id = ? AND device_id = ? AND message_type = ? AND acknowledged_at IS NULL", id, deviceID, bridge.MsgJobCancel).
		Update("acknowledged_at", now).Error
}

func (r *Repository) AckBridgeOutbox(id, deviceID string, now time.Time) error {
	return r.db.Model(&model.BridgeControlOutbox{}).
		Where("id = ? AND device_id = ? AND acknowledged_at IS NULL", id, deviceID).
		Update("acknowledged_at", now).Error
}

func (r *Repository) ExpiredElevationJobs(now time.Time, limit int) ([]model.BridgeJob, error) {
	var rows []model.BridgeJob
	err := r.db.Where("execution_phase = ? AND elevation_expires_at IS NOT NULL AND elevation_expires_at <= ?", "awaiting_local_elevation", now).
		Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *Repository) ActiveBridgeAttemptsForDevice(deviceID string) ([]model.BridgeJobAttempt, error) {
	var rows []model.BridgeJobAttempt
	err := r.db.Where("device_id = ? AND execution_phase IN ?", deviceID, []string{
		"offered", "prepared", "awaiting_local_elevation", "start_authorized", "starting", "submitted", "running",
	}).Order("created_at DESC").Find(&rows).Error
	return rows, err
}

func (r *Repository) StaleBridgeJobsForReconcile(now time.Time, cutoff time.Time, limit int) ([]model.BridgeJob, error) {
	var rows []model.BridgeJob
	err := r.db.Where("execution_phase IN ? AND reconcile_state = ? AND updated_at <= ?",
		[]string{"start_authorized", "starting", "submitted", "running"}, "observed", cutoff).
		Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *Repository) ActiveBridgeJobCountForUser(userID string) (int64, error) {
	var count int64
	err := r.db.Model(&model.BridgeJob{}).Where("user_id = ? AND execution_phase IN ?", userID, []string{
		"queued", "offered", "prepared", "awaiting_local_elevation", "start_authorized", "starting", "submitted", "running",
	}).Count(&count).Error
	return count, err
}

func (r *Repository) WithBridgeTx(fn func(tx *gorm.DB) error) error {
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		err = r.db.Transaction(fn)
		if err == nil {
			return nil
		}
		msg := strings.ToLower(err.Error())
		if !strings.Contains(msg, "database is locked") && !strings.Contains(msg, "sqlite_busy") {
			return err
		}
		time.Sleep(time.Duration(20*(attempt+1)) * time.Millisecond)
	}
	return err
}

func (r *Repository) AppendBridgeJobEventTx(tx *gorm.DB, jobID, userID, attemptID, eventType string, payload any, now time.Time) error {
	return appendBridgeJobEventTx(tx, jobID, userID, attemptID, eventType, payload, now)
}
