package app

import (
	"context"
	"log"
	"time"

	"veritas/internal/store"
	"veritas/internal/tasks"
)

// StartScheduler runs the daily discovery (and Monday review) for every
// active profile, one profile at a time to respect rate limits.
func (a *App) StartScheduler(ctx context.Context) {
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.tick(ctx)
			}
		}
	}()
}

func (a *App) tick(ctx context.Context) {
	g := a.Root.Global.Get()
	if !g.Scheduler {
		return
	}
	now := time.Now()
	if now.Format("15:04") < g.DailyTime {
		return
	}
	today := now.Format("2006-01-02")
	for _, m := range a.Root.List() {
		if !m.Active || a.Locked(m.ID) {
			continue
		}
		ps, err := a.Root.Profile(m.ID)
		if err != nil {
			continue
		}
		jd := ps.Jobs.Get()
		if jd.LastDaily == today {
			continue
		}
		_ = ps.Jobs.Update(func(d *store.JobsDoc) error { d.LastDaily = today; return nil })
		pid := m.ID
		if _, running := a.Tasks.Running(pid, "Descoberta diária"); running {
			continue
		}
		log.Printf("scheduler: descoberta diária para %s", pid)
		done := make(chan struct{})
		a.Tasks.Start(pid, "Descoberta diária", "/p/"+pid+"/jobs", func(c context.Context, r tasks.Reporter) error {
			defer close(done)
			err := a.RunDiscovery(c, pid, r)
			if now.Weekday() == time.Monday && ps.Business.Get().Enabled && jd.LastWeekly != today {
				r.Logf("Segunda-feira: a preparar a reunião semanal…")
				if e := a.RunWeeklyReview(c, pid); e != nil {
					r.Logf("⚠️ reunião semanal: %v", e)
				}
				_ = ps.Jobs.Update(func(d *store.JobsDoc) error { d.LastWeekly = today; return nil })
			}
			return err
		})
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
	}
}
