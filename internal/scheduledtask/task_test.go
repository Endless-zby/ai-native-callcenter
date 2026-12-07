// SPDX-License-Identifier: Apache-2.0

package scheduledtask

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/catalog"
)

type floorCatalog struct {
	dids     []catalog.DID
	queues   []catalog.Queue
	staffing map[uuid.UUID][]catalog.QueueAgent
}

func (floor floorCatalog) DIDs(context.Context) ([]catalog.DID, error) { return floor.dids, nil }

func (floor floorCatalog) Queues(context.Context) ([]catalog.Queue, error) {
	return floor.queues, nil
}

func (floor floorCatalog) QueueAgents(_ context.Context, id uuid.UUID) ([]catalog.QueueAgent, error) {
	return floor.staffing[id], nil
}

type availabilityFunc func(context.Context, []uuid.UUID) ([]uuid.UUID, error)

func (read availabilityFunc) AvailableAgentIDs(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	return read(ctx, ids)
}

func TestFloorChecksOnlyMonitoredQueueMembers(t *testing.T) {
	front, reservations, empty, other := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	bot, emptyBot, otherBot := uuid.New(), uuid.New(), uuid.New()
	shared, frontOnly, unrelated := uuid.New(), uuid.New(), uuid.New()
	catalog := floorCatalog{
		dids: []catalog.DID{
			{ID: uuid.New(), IsEnabled: true, AllowInbound: true, FlowID: &bot, FallbackQueueID: &front},
			{ID: uuid.New(), IsEnabled: true, AllowInbound: true, FlowID: &bot, FallbackQueueID: &reservations},
			{ID: uuid.New(), IsEnabled: true, AllowInbound: true, FlowID: &bot, FallbackQueueID: &front},
			{ID: uuid.New(), IsEnabled: true, AllowInbound: true, FlowID: &emptyBot, FallbackQueueID: &empty},
			{ID: uuid.New(), IsEnabled: true, AllowInbound: true, FlowID: &otherBot, FallbackQueueID: &other},
		},
		queues: []catalog.Queue{
			{ID: front, IsEnabled: true}, {ID: reservations, IsEnabled: true},
			{ID: empty, IsEnabled: true}, {ID: other, IsEnabled: true},
		},
		staffing: map[uuid.UUID][]catalog.QueueAgent{
			front:        {{AgentID: shared}, {AgentID: frontOnly}},
			reservations: {{AgentID: shared}},
			other:        {{AgentID: unrelated}},
		},
	}
	readCount := 0
	service := New(nil, catalog, availabilityFunc(func(_ context.Context, got []uuid.UUID) ([]uuid.UUID, error) {
		readCount++
		if len(got) != 2 || !slices.Contains(got, shared) || !slices.Contains(got, frontOnly) {
			t.Fatalf("queried agents %v, want only the two distinct monitored queue members", got)
		}
		return []uuid.UUID{shared}, nil
	}), nil, nil)
	ctx := context.Background()
	now := time.Now()
	floor := service.readFloor(ctx, now, 1, []Task{
		{FlowID: bot, IsEnabled: true}, {FlowID: emptyBot, IsEnabled: true}, {FlowID: otherBot},
	}, slog.Default())
	if observed := floor[bot]; observed == nil || len(observed.queueIDs) != 2 || observed.readyCount != 1 {
		t.Errorf("bot observation = %+v, want two distinct queues and one available agent", observed)
	}
	if floor[otherBot] != nil {
		t.Error("disabled task caused another bot's queue to be checked")
	}
	floor = service.readFloor(ctx, now, 1, []Task{{FlowID: emptyBot, IsEnabled: true}}, slog.Default())
	if observation := floor[emptyBot]; observation == nil || observation.readyCount != 0 {
		t.Errorf("empty queue observation = %+v, want zero available", observation)
	}
	if readCount != 1 {
		t.Errorf("made %d availability reads, want one batch and no read for the empty queue", readCount)
	}
}

type observationStore struct {
	Store
	tasks        []Task
	observations map[uuid.UUID]Task
	alerts       map[uuid.UUID][]Delivery
	failedTaskID uuid.UUID
	cancelledID  uuid.UUID
}

func (store *observationStore) List(context.Context) ([]Task, error) {
	return store.tasks, nil
}

func (store *observationStore) Observe(_ context.Context, task Task, _ *time.Time, cancelPriorAlerts bool, deliveries []Delivery) error {
	if task.ID == store.failedTaskID {
		return errors.New("observation write failed")
	}
	store.observations[task.ID] = task
	store.alerts[task.ID] = deliveries
	if cancelPriorAlerts {
		store.cancelledID = task.ID
	}
	return nil
}

func TestAnObservationFailureDoesNotAffectTheOtherBot(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 30, 0, 0, time.UTC)
	since, lastChecked := now.Add(-30*time.Minute), now.Add(-time.Minute)
	didA, didB, flowA, flowB, queue := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	taskA := Task{
		ID: uuid.New(), FlowID: flowA, QueueID: queue, QueueIDs: []uuid.UUID{queue}, IsEnabled: true, Status: StatusUnavailable,
		ThresholdSec: 1800, LastCheckedAt: &lastChecked, UnavailableSinceAt: &since,
		Channel: ChannelSMS, Recipients: []string{"13800000001"},
	}
	taskB := taskA
	taskB.ID, taskB.FlowID, taskB.Recipients = uuid.New(), flowB, []string{"13800000002"}
	store := &observationStore{
		tasks: []Task{taskA, taskB}, observations: make(map[uuid.UUID]Task),
		alerts: make(map[uuid.UUID][]Delivery), failedTaskID: taskA.ID,
	}
	floor := floorCatalog{
		dids: []catalog.DID{
			{ID: didA, Number: "95001", IsEnabled: true, AllowInbound: true, FlowID: &flowA, FallbackQueueID: &queue},
			{ID: didB, Number: "95002", IsEnabled: true, AllowInbound: true, FlowID: &flowB, FallbackQueueID: &queue},
		},
		queues: []catalog.Queue{{ID: queue, Name: "Front desk", IsEnabled: true}},
	}
	service := New(store, floor, nil, nil, new(ReadyHistory))
	checked := service.check(context.Background(), now, func() uint64 { return 1 }, 1, slog.Default())
	if checked.epoch != 1 || !slices.Equal(checked.alertTaskIDs, []uuid.UUID{taskB.ID}) {
		t.Fatalf("eligible tasks = %+v, want only the verified task", checked)
	}
	if observed := store.observations[taskB.ID]; observed.UnavailableSinceAt == nil || !observed.UnavailableSinceAt.Equal(since) {
		t.Fatalf("other bot lost its timer: %+v", observed)
	}
	alert := store.alerts[taskB.ID]
	if len(alert) != 1 || alert[0].QueueName != "Front desk" || alert[0].Recipient != taskB.Recipients[0] {
		t.Fatalf("other bot did not enqueue its own alert: %+v", alert)
	}
}

func TestBotSelectionAndLegacyNumberBothResolveTheQueueSet(t *testing.T) {
	fallback, second, other, didID, flowID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	dids := []catalog.DID{
		{ID: didID, IsEnabled: true, AllowInbound: true, FlowID: &flowID, FallbackQueueID: &fallback},
		{ID: uuid.New(), IsEnabled: true, AllowInbound: true, FlowID: &flowID, FallbackQueueID: &second},
	}
	floor := floorCatalog{dids: dids, queues: []catalog.Queue{
		{ID: fallback, IsEnabled: true}, {ID: second, IsEnabled: true}, {ID: other, IsEnabled: true},
	}}
	service := New(nil, floor, nil, nil, nil)
	draft := Task{Name: "Front desk", FlowID: flowID, ThresholdSec: 1800, Channel: ChannelWebhook, Recipients: []string{"desk"}}
	if err := service.validate(context.Background(), &draft); err != nil || len(draft.QueueIDs) != 2 {
		t.Fatalf("derived queue set = %v, %v; want both queues", draft.QueueIDs, err)
	}
	legacy := draft
	legacy.FlowID, legacy.DIDID, legacy.QueueID = uuid.Nil, didID, fallback
	if err := service.validate(context.Background(), &legacy); err != nil || legacy.FlowID != flowID || !slices.Equal(legacy.QueueIDs, draft.QueueIDs) {
		t.Fatalf("legacy number was mapped incorrectly: %+v, %v", legacy, err)
	}
	legacy.QueueID = other
	var invalid *ValidationError
	if err := service.validate(context.Background(), &legacy); !errors.As(err, &invalid) || invalid.Rule != "FALLBACK_QUEUE_MISMATCH" {
		t.Fatalf("accepted independent queue: %v", err)
	}
	dids[0].FallbackQueueID = nil
	dids[1].FallbackQueueID = nil
	if err := service.validate(context.Background(), &draft); !errors.As(err, &invalid) || invalid.Rule != "ENABLED_FALLBACK_QUEUES_REQUIRED" {
		t.Fatalf("accepted bot without a fallback queue: %v", err)
	}
}

func TestChangingFallbackQueueStartsANewAlertPeriod(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 30, 0, 0, time.UTC)
	since, lastChecked := now.Add(-30*time.Minute), now.Add(-time.Minute)
	oldQueue, newQueue, didID, flowID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	task := Task{
		ID: uuid.New(), FlowID: flowID, QueueID: oldQueue, QueueIDs: []uuid.UUID{oldQueue}, IsEnabled: true, Status: StatusUnavailable,
		HasAlerted: true, ThresholdSec: 1800, LastCheckedAt: &lastChecked, UnavailableSinceAt: &since,
	}
	store := &observationStore{
		tasks: []Task{task}, observations: make(map[uuid.UUID]Task), alerts: make(map[uuid.UUID][]Delivery),
	}
	floor := floorCatalog{
		dids:   []catalog.DID{{ID: didID, IsEnabled: true, AllowInbound: true, FlowID: &flowID, FallbackQueueID: &newQueue}},
		queues: []catalog.Queue{{ID: oldQueue, IsEnabled: true}, {ID: newQueue, IsEnabled: true}},
	}
	service := New(store, floor, nil, nil, new(ReadyHistory))
	checked := service.check(context.Background(), now, func() uint64 { return 1 }, 1, slog.Default())
	observed := store.observations[task.ID]
	if observed.QueueID != newQueue || observed.UnavailableSinceAt == nil || !observed.UnavailableSinceAt.Equal(now) {
		t.Fatalf("observation carried old queue or timer: %+v", observed)
	}
	if observed.HasAlerted || len(checked.alertTaskIDs) != 0 || store.cancelledID != task.ID {
		t.Fatalf("old queue alert survived the switch: %+v, %+v", observed, checked)
	}
}

func TestContinuousUnavailability(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	zero, one := 0, 1
	task := Task{IsEnabled: true, ThresholdSec: 1800}
	task = observe(task, start, "", true, false, &zero, time.Time{})
	for minute := 1; minute <= 30; minute++ {
		now := start.Add(time.Duration(minute) * time.Minute)
		task = observe(task, now, "", true, true, &zero, time.Time{})
		if shouldAlert(task, now) != (minute == 30) {
			t.Fatalf("minute %d: unexpected alert decision", minute)
		}
	}
	task.HasAlerted = true
	task = observe(task, start.Add(31*time.Minute), "", true, true, &zero, time.Time{})
	if shouldAlert(task, start.Add(31*time.Minute)) {
		t.Fatal("sent another alert during the same episode")
	}
	task = observe(task, start.Add(32*time.Minute), "", true, true, &one, time.Time{})
	if task.Status != StatusAvailable || task.HasAlerted || task.UnavailableSinceAt != nil {
		t.Fatalf("availability did not clear the episode: %+v", task)
	}
	newStart := start.Add(33 * time.Minute)
	task = observe(task, newStart, "", true, true, &zero, time.Time{})
	if !task.UnavailableSinceAt.Equal(newStart) || shouldAlert(task, newStart) {
		t.Fatal("a new episode did not start from zero")
	}
}

func TestUnknownOrInterruptedObservation(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	zero := 0
	task := observe(Task{IsEnabled: true, ThresholdSec: 1800}, start, "", true, true, &zero, time.Time{})
	task.HasAlerted = true
	for _, scenario := range []struct {
		name      string
		isKnown   bool
		sameEpoch bool
		gap       time.Duration
	}{
		{"unknown", false, false, time.Minute},
		{"reconnected", true, false, time.Minute},
		{"missed observations", true, true, 2 * time.Minute},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			next := start.Add(scenario.gap)
			var count *int
			if scenario.isKnown {
				count = &zero
			}
			observed := observe(task, next, "", true, scenario.sameEpoch, count, time.Time{})
			if !scenario.isKnown {
				if observed.Status != StatusUnknown || observed.UnavailableSinceAt != nil {
					t.Fatalf("ambiguous observations became unavailable: %+v", observed)
				}
				next = next.Add(time.Minute)
				observed = observe(observed, next, "", true, true, &zero, time.Time{})
			}
			if !observed.UnavailableSinceAt.Equal(next) || observed.HasAlerted || shouldAlert(observed, next) {
				t.Fatal("unobserved time carried the previous episode into the new count")
			}
		})
	}
}

func TestBriefQueueRecoveryBreaksTheUnavailablePeriod(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	previousCheck := start.Add(29 * time.Minute)
	nextCheck := start.Add(30 * time.Minute)
	count := 0
	task := Task{
		IsEnabled: true, ThresholdSec: 1800, Status: StatusUnavailable,
		UnavailableSinceAt: &start, LastCheckedAt: &previousCheck,
	}
	member, other := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	staffing := []uuid.UUID{member}
	var history ReadyHistory
	history.Record(other, previousCheck.Add(time.Second))
	observed := observe(task, nextCheck, "", true, true, &count, history.latest(staffing))
	if !shouldAlert(observed, nextCheck) {
		t.Fatal("a ready agent from another queue interrupted the count")
	}
	history.Record(member, previousCheck.Add(10*time.Second))
	for _, hasAlerted := range []bool{false, true} {
		task.HasAlerted = hasAlerted
		observed = observe(task, nextCheck, "", true, true, &count, history.latest(staffing))
		if !observed.UnavailableSinceAt.Equal(nextCheck) || observed.HasAlerted || shouldAlert(observed, nextCheck) {
			t.Fatalf("brief availability did not reset the alert: %+v", observed)
		}
	}
	laterCheck := nextCheck.Add(time.Minute)
	observed = observe(observed, laterCheck, "", true, true, &count, history.latest(staffing))
	if !observed.UnavailableSinceAt.Equal(nextCheck) {
		t.Fatal("the same event reset the count twice")
	}
}

func TestDailyWindowCrossesMidnight(t *testing.T) {
	window := &Window{Timezone: "Asia/Shanghai", StartTime: "22:00", EndTime: "06:00"}
	if err := window.validate(); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 1, 14, 0, 0, 0, time.UTC)
	first, isOpen := window.period(start)
	if !isOpen || first != "2026-01-01" {
		t.Fatalf("start: %q, %v", first, isOpen)
	}
	if next, isOpen := window.period(start.Add(2 * time.Hour)); !isOpen || next != first {
		t.Fatal("midnight reset a single overnight window")
	}
	if _, isOpen := window.period(start.Add(8 * time.Hour)); isOpen {
		t.Fatal("window remained open at its exclusive end")
	}
	if next, isOpen := window.period(start.Add(24 * time.Hour)); !isOpen || next == first {
		t.Fatal("next day's window retained the previous day's identity")
	}
}
