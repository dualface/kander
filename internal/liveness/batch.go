package liveness

import (
	"context"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

const (
	DefaultBatchBudget      = 10 * time.Second
	DefaultBatchConcurrency = 4
)

type TaskInput struct {
	Entry     board.Entry
	Text      string
	ReadError error
}

type BatchOptions struct {
	Budget      time.Duration
	Concurrency int
}

func (o BatchOptions) normalize() BatchOptions {
	if o.Budget <= 0 {
		o.Budget = DefaultBatchBudget
	}
	if o.Concurrency <= 0 {
		o.Concurrency = DefaultBatchConcurrency
	}
	return o
}

func runWorkerPool(ctx context.Context, concurrency, count int, run func(index int), onCanceled func(index int)) {
	if count == 0 {
		return
	}
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(concurrency, count) {
		workers.Go(func() {
			for i := range jobs {
				run(i)
			}
		})
	}
	for i := range count {
		if onCanceled != nil {
			select {
			case <-ctx.Done():
				onCanceled(i)
			case jobs <- i:
			}
			continue
		}
		jobs <- i
	}
	close(jobs)
	workers.Wait()
}

func ClassifyTasksContext(ctx context.Context, tasks []TaskInput, options BatchOptions) []Report {
	options = options.normalize()
	ctx, cancel := context.WithTimeout(ctx, options.Budget)
	defer cancel()
	inputs := append([]TaskInput(nil), tasks...)
	reports := make([]Report, len(inputs))
	runWorkerPool(ctx, options.Concurrency, len(inputs), func(i int) {
		input := inputs[i]
		if ctx.Err() != nil {
			reports[i] = uncollectedReport(input, ctx.Err())
		} else if input.ReadError != nil {
			reports[i] = uncollectedReport(input, input.ReadError)
		} else {
			reports[i] = ClassifyTaskContext(ctx, input.Entry, input.Text)
		}
	}, func(i int) {
		reports[i] = uncollectedReport(inputs[i], ctx.Err())
	})
	return reports
}

func uncollectedReport(input TaskInput, err error) Report {
	out := unknownFrom(input.Entry, input.Text, t("liveness.batch_not_observed", probe.FailureDetail(err)))
	out.Identity = identityFrom(input.Entry, input.Text)
	return out
}

func ObserveExecutors(ctx context.Context, executions []remote.RetainedExecution) []string {
	statuses := make([]string, len(executions))
	var inputs []TaskInput
	var indexes []int
	for i, execution := range executions {
		statuses[i] = Unknown
		if terminal.HasCapability(execution.Window, func(c terminal.Capabilities) bool { return !c.Container }) {
			continue
		}
		inputs = append(inputs, TaskInput{Entry: board.Entry{TaskID: execution.TaskID}, Text: executorText(execution)})
		indexes = append(indexes, i)
	}
	for n, report := range ClassifyTasksContext(ctx, inputs, BatchOptions{}) {
		i := indexes[n]
		session := ParseSessionValue(executions[i].Session)
		if report.Status == Stopped && (session == nil || session.Reference == "") {
			continue
		}
		statuses[i] = report.Status
	}
	return statuses
}

func executorText(execution remote.RetainedExecution) string {
	return "- " + board.FieldSession + ": " + execution.Session + "\n- " + board.FieldWindow + ": " + execution.Window + "\n"
}
