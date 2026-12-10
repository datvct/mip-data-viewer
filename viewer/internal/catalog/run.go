package catalog

import (
	"context"
	"log"
)

const (
	contentTask = "content"
	imageTask   = "image"
)

type catalogRunKey struct{ site, task string }

type catalogRun struct {
	key     catalogRunKey
	pause   context.Context
	stop    context.CancelFunc
	current string
}

func (service *Service) registerRun(site, task string) *catalogRun {
	key := catalogRunKey{site, task}
	pause, stop := context.WithCancel(context.Background())
	run := &catalogRun{key: key, pause: pause, stop: stop}
	service.jobs[key] = run
	return run
}

func (service *Service) finishRun(run *catalogRun) {
	service.jobMu.Lock()
	delete(service.jobs, run.key)
	run.stop()
	service.jobMu.Unlock()
}

// beginUnit and the pause handler use the same lock. A unit already claimed
// can finish and persist using its own context.
func (service *Service) beginUnit(run *catalogRun, title string) bool {
	service.jobMu.Lock()
	defer service.jobMu.Unlock()
	if run.pause.Err() != nil {
		return false
	}
	run.current = title
	return true
}

func (run *catalogRun) acquire(slot chan struct{}) bool {
	select {
	case slot <- struct{}{}:
		return true
	case <-run.pause.Done():
		return false
	}
}

func recordTaskError(ctx context.Context, db *catalogDatabase, task string, err error) {
	log.Printf("Catalog %s (%s): %v", db.site, task, err)
	_, _ = db.ExecContext(ctx, `INSERT INTO catalog_job_errors(task,error) VALUES($1,$2)
		ON CONFLICT(task) DO UPDATE SET error=excluded.error`, db.taskKey(task), err.Error())
}

func prepareCatalogRun(ctx context.Context, db *catalogDatabase, tasks []string, retryReview bool) error {
	if len(tasks) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, task := range tasks {
		if _, err := tx.ExecContext(ctx, "DELETE FROM catalog_task_pauses WHERE task=$1", db.taskKey(task)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM catalog_job_errors WHERE task=$1", db.taskKey(task)); err != nil {
			return err
		}
		query := "UPDATE products SET content_status='pending',content_error=NULL WHERE site=$1 AND current=1 AND content_status='error'"
		if task == imageTask {
			query = "UPDATE products SET image_status='pending',image_error=NULL WHERE site=$1 AND current=1 AND (image_status IN ('error','no_match') OR (image_status='review' AND image_gallery_json IS NOT NULL))"
		} else if retryReview {
			query = "UPDATE products SET content_status='pending',content_error=NULL WHERE site=$1 AND current=1 AND content_status IN ('error','review')"
		}
		if _, err := tx.ExecContext(ctx, query, db.site); err != nil {
			return err
		}
	}
	return tx.Commit()
}
