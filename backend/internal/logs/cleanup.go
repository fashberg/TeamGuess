package logs

import (
	"context"
	"time"
)

// cleanupBatch: rows per DELETE statement (keeps locks and WAL bursts small).
const cleanupBatch = 10000

// Cleanup applies the retention: non-critical rows older than logDays, critical rows older than auditDays.
// Values <= 0 disable the respective deletion. Returns the number of deleted rows (normal, critical).
func Cleanup(ctx context.Context, db DB, now time.Time, logDays, auditDays int) (normal, critical int64, err error) {
	del := func(cutoff time.Time, crit bool) (int64, error) {
		var total int64
		for {
			tag, err := db.Exec(ctx, `DELETE FROM system_logs WHERE id IN (
				SELECT id FROM system_logs WHERE ts < $1 AND critical = $2 LIMIT $3)`, cutoff, crit, cleanupBatch)
			if err != nil {
				return total, err
			}
			total += tag.RowsAffected()
			if tag.RowsAffected() < cleanupBatch {
				return total, nil
			}
		}
	}
	if logDays > 0 {
		if normal, err = del(now.AddDate(0, 0, -logDays), false); err != nil {
			return normal, 0, err
		}
	}
	if auditDays > 0 {
		critical, err = del(now.AddDate(0, 0, -auditDays), true)
	}
	return normal, critical, err
}
