package projects

import "context"

const morningSchema = `
CREATE TABLE IF NOT EXISTS morning_blocks (
 id INTEGER PRIMARY KEY CHECK(id=1),
 ids TEXT NOT NULL -- JSON array of task IDs
);
`

// MorningBlocks compares open blocked tasks with the previous morning.
// Called only for a claimed daily reminder. Opening the digest never
// consumes the baseline, and restarts keep it.
func (s *Store) MorningBlocks(ctx context.Context) (total, added int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	var ids string
	err = tx.QueryRowContext(ctx, `
 SELECT json_group_array(id) FROM (SELECT `+taskCols+` AS blocked
 FROM project_tasks WHERE status IN ('todo','doing','review')) WHERE blocked`).Scan(&ids)
	if err != nil {
		return 0, 0, err
	}
	// With no previous check there is no evidence that a block is new.
	err = tx.QueryRowContext(ctx, `SELECT json_array_length(?1),
 (SELECT count(*) FROM json_each(?1) WHERE value NOT IN
 (SELECT value FROM json_each(coalesce((SELECT ids FROM morning_blocks),?1))))`, ids).Scan(&total, &added)
	if err != nil {
		return 0, 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO morning_blocks(id,ids) VALUES(1,?)`, ids); err != nil {
		return 0, 0, err
	}
	return total, added, tx.Commit()
}
