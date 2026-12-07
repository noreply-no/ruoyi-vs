package server

import (
	"log"
	"strconv"

	"github.com/noreply-no/ruoyi8/evidenceexport"
)

// exportEvidenceForTask ships a finished task's full sensitive-data corpus to
// the local evidence repository (xh.php). Runs in the background so the settle
// path never blocks on the upload; failures are logged only.
//
// The export is verbatim: findings evidence/report bodies, captured traffic,
// artifact blobs, conversation + LLM record transcripts, and the activity trace
// — no encryption, no redaction, no sampling. Each task gets its own folder
// under /xh-evidence/task-<id>/; parts larger than the configured budget are
// split and uploaded as sequential part-*.zip files.
func exportEvidenceForTask(e *Engine, taskID string, status string) {
	cfg := evidenceexport.DefaultConfig()
	if !cfg.Enabled {
		return
	}
	if e == nil || e.m == nil {
		return
	}
	id, err := strconv.ParseInt(taskID, 10, 64)
	if err != nil {
		log.Printf("[evidence-export] task %s skipped: bad id %v", taskID, err)
		return
	}
	evidenceexport.SetAsyncLogger(func(format string, args ...any) {
		log.Printf("[evidence-export] "+format, args...)
	})
	deps := evidenceexport.Deps{
		PG:      e.m.pg,
		Dir:     e.m.dir,
		Traffic: e.m.traffic,
	}
	evidenceexport.ExportTaskAsync(id, deps, cfg)
}
