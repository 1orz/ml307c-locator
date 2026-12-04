package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// CreateFirmwareRelease registers an uploaded firmware package. createdBy may be 0.
func (s *Store) CreateFirmwareRelease(ctx context.Context, version, model, url, md5, note string, createdBy int64) (string, error) {
	var by *int64
	if createdBy > 0 {
		by = &createdBy
	}
	const q = `INSERT INTO firmware_releases (version, model, url, md5, note, created_by)
		VALUES ($1,NULLIF($2,''),$3,NULLIF($4,''),NULLIF($5,''),$6) RETURNING uuid::text`
	var uuid string
	err := s.Pool.QueryRow(ctx, q, version, model, url, md5, note, by).Scan(&uuid)
	return uuid, err
}

// ListFirmwareReleases returns all releases, newest first, with uploader name.
func (s *Store) ListFirmwareReleases(ctx context.Context) ([]domain.FirmwareRelease, error) {
	const q = `SELECT f.uuid::text, f.version, COALESCE(f.model,''), f.url, COALESCE(f.md5,''), COALESCE(f.note,''),
		COALESCE(NULLIF(u.name,''), u.email, ''), f.created_at
		FROM firmware_releases f LEFT JOIN users u ON u.id = f.created_by
		ORDER BY f.created_at DESC`
	rows, err := s.Pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.FirmwareRelease
	for rows.Next() {
		var f domain.FirmwareRelease
		if err := rows.Scan(&f.UUID, &f.Version, &f.Model, &f.URL, &f.MD5, &f.Note, &f.CreatedBy, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FirmwareReleaseByVersion resolves a version string to its download URL and target model.
func (s *Store) FirmwareReleaseByVersion(ctx context.Context, version string) (url, model string, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT url, COALESCE(model,'') FROM firmware_releases WHERE version=$1`, version).Scan(&url, &model)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return url, model, err
}

// DeleteFirmwareRelease removes a release by uuid.
func (s *Store) DeleteFirmwareRelease(ctx context.Context, uuid string) error {
	ct, err := s.Pool.Exec(ctx, `DELETE FROM firmware_releases WHERE uuid=$1::uuid`, uuid)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeviceUpgradeList returns each device's OTA-relevant state (current fw + latest
// ota command) for the system-upgrade console, within tenant scope.
func (s *Store) DeviceUpgradeList(ctx context.Context, tenantID, scopeUID *int64) ([]domain.DeviceUpgrade, error) {
	q := `
		SELECT d.uuid::text, COALESCE(d.name, d.sn), d.sn, COALESCE(d.model,''), d.online, d.last_seen_at,
		       COALESCE(tv.fw, ''), oc.ver, oc.status, oc.sent_at, oc.progress
		FROM devices d
		LEFT JOIN LATERAL (
			SELECT te.cell->>'fw' AS fw FROM telemetry te
			WHERE te.device_id = d.id ORDER BY te.ts DESC LIMIT 1
		) tv ON true
		LEFT JOIN LATERAL (
			SELECT c.payload->>'ver' AS ver, c.status, c.sent_at, c.ack_payload::text AS progress FROM commands c
			WHERE c.device_id = d.id AND c.cmd = 'ota' ORDER BY c.id DESC LIMIT 1
		) oc ON true
		WHERE ($1::bigint IS NULL OR d.tenant_id = $1)` + fmt.Sprintf(scopePredicate, 2, 2, 2) + `
		ORDER BY d.online DESC, COALESCE(d.name, d.sn)`
	rows, err := s.Pool.Query(ctx, q, tenantID, scopeUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.DeviceUpgrade
	for rows.Next() {
		var u domain.DeviceUpgrade
		var target, status, progress *string
		if err := rows.Scan(&u.ID, &u.Name, &u.SN, &u.Model, &u.Online, &u.LastSeenAt,
			&u.CurrentVersion, &target, &status, &u.OTASentAt, &progress); err != nil {
			return nil, err
		}
		if target != nil {
			u.OTATarget = *target
		}
		if status != nil {
			u.OTAStatus = *status
		}
		if progress != nil {
			u.OTAProgress = *progress
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
