package control

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coachpo/cloudex/apps/api/internal/runtime"
	"github.com/coachpo/cloudex/apps/api/internal/store"
)

// lifecycleEngine stands in for Docker and records the calls that decide
// whether a container was started and which volumes were removed.
type lifecycleEngine struct {
	runtime.Engine
	containers map[int]*runtime.Container
	starts     int
	purged     []string
	inspectErr error // returned by the next Inspect only
	sshKeyErr  error
	startErr   error // returned by the next Start before touching the container
	stop       func(*runtime.Container) error
	ensure     func() error
	hasImage   func(string) bool
}

func (e *lifecycleEngine) HasImage(_ context.Context, image string) (bool, error) {
	return e.hasImage == nil || e.hasImage(image), nil
}

func (e *lifecycleEngine) Inspect(_ context.Context, s runtime.Spec) (runtime.Container, error) {
	if err := e.inspectErr; err != nil {
		e.inspectErr = nil
		return runtime.Container{}, err
	}
	if c := e.containers[s.Generation]; c != nil {
		return *c, nil
	}
	return runtime.Container{}, runtime.ErrMissing
}

func (e *lifecycleEngine) Ensure(_ context.Context, s runtime.Spec) (runtime.Container, error) {
	if e.ensure != nil {
		if err := e.ensure(); err != nil {
			return runtime.Container{}, err
		}
	}
	if e.containers[s.Generation] == nil {
		if e.hasImage != nil && !e.hasImage(s.Image) {
			return runtime.Container{}, fmt.Errorf("workspace image %q not found", s.Image)
		}
		e.containers[s.Generation] = &runtime.Container{
			ID: fmt.Sprintf("generation-%d", s.Generation), ImageID: "fixture", State: "created",
			Labels: map[string]string{runtime.CreationOperationLabel: s.CreationOperationID},
		}
	}
	return *e.containers[s.Generation], nil
}

func (e *lifecycleEngine) container(id string) *runtime.Container {
	for _, c := range e.containers {
		if c.ID == id {
			return c
		}
	}
	panic("lifecycle used an unknown container: " + id)
}

func (e *lifecycleEngine) SyncAuthorizedKeys(context.Context, string, []string) error { return nil }
func (e *lifecycleEngine) SSHHostKey(context.Context, string) (string, error) {
	if e.sshKeyErr != nil {
		return "", e.sshKeyErr
	}
	return "fixture-host-key", nil
}

func (e *lifecycleEngine) Start(_ context.Context, id string) error {
	if err := e.startErr; err != nil {
		e.startErr = nil
		return err
	}
	e.starts++
	e.container(id).State = "running"
	return nil
}

func (e *lifecycleEngine) Stop(_ context.Context, id string) error {
	if e.stop != nil {
		return e.stop(e.container(id))
	}
	e.container(id).State = "exited"
	return nil
}

func (e *lifecycleEngine) Remove(_ context.Context, s runtime.Spec) error {
	delete(e.containers, s.Generation)
	return nil
}

func (e *lifecycleEngine) Purge(_ context.Context, s runtime.Spec, purgeAll bool) error {
	if purgeAll {
		e.purged = append(e.purged, "all volumes")
	} else {
		e.purged = append(e.purged, "project volume")
	}
	return nil
}

func (e *lifecycleEngine) Run(context.Context, string, runtime.Exec) (int, error) { return 0, nil }

func runOperation(t *testing.T, c *Control, id, kind string, purge bool) store.Operation {
	t.Helper()
	ctx := t.Context()
	op, err := c.Store.Enqueue(ctx, id, kind, purge, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !c.operation(ctx) {
		t.Fatalf("%s was not processed", kind)
	}
	if op, err = c.Store.Operation(ctx, op.ID); err != nil {
		t.Fatal(err)
	}
	return op
}

func TestStartThatNeverReachedDockerDoesNotBreakWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name     string
		missing  bool
		observed string
	}{
		{name: "container could not be read", observed: "stopped"},
		{name: "container is gone", missing: true, observed: "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, w, ci := seedRecoveryWorkspace(t, "stopped", nil)
			engine := &lifecycleEngine{containers: map[int]*runtime.Container{1: &ci}, inspectErr: errors.New("Docker is unavailable")}
			if tc.missing {
				engine.containers, engine.inspectErr = map[int]*runtime.Container{}, nil
			}
			c := &Control{Store: db, Engine: engine}
			op := runOperation(t, c, w.ID, "start", false)
			ws, err := db.Workspace(ctx, w.ID)
			if err != nil || op.Status != "failed" || op.Error == "" || engine.starts != 0 ||
				ws.Observed != "stopped" || ws.Desired != "stopped" || ws.Error != "" {
				t.Fatalf("unsent Start changed the Workspace: operation=%+v starts=%d workspace=%+v err=%v", op, engine.starts, ws, err)
			}
			// Reconciliation, not the failed operation, reports a container that is really gone.
			reconcileOnce(ctx, c)
			if ws, err = db.Workspace(ctx, w.ID); err != nil || ws.Observed != tc.observed {
				t.Fatalf("reconciliation after the failed Start: %+v %v", ws, err)
			}
			if tc.missing {
				return
			}
			if op = runOperation(t, c, w.ID, "start", false); op.Status != "succeeded" || engine.starts != 1 {
				t.Fatalf("Start could not be retried: %+v starts=%d", op, engine.starts)
			}
		})
	}
}

func TestStartRejectedByRuntimeCanBeRetried(t *testing.T) {
	ctx := t.Context()
	db, w, ci := seedRecoveryWorkspace(t, "stopped", nil)
	preflightErr := errors.New("runtime could not verify the container before Start")
	engine := &lifecycleEngine{containers: map[int]*runtime.Container{1: &ci}, startErr: preflightErr}
	c := &Control{Store: db, Engine: engine}

	op := runOperation(t, c, w.ID, "start", false)
	ws, err := db.Workspace(ctx, w.ID)
	if err != nil || op.Status != "failed" || op.Error != preflightErr.Error() || engine.starts != 0 ||
		ws.Observed != "stopped" || ws.Desired != "stopped" || ws.Error != "" || ws.StartUnverified {
		t.Fatalf("rejected Start changed the Workspace: operation=%+v starts=%d workspace=%+v err=%v", op, engine.starts, ws, err)
	}
	if op = runOperation(t, c, w.ID, "start", false); op.Status != "succeeded" || engine.starts != 1 {
		t.Fatalf("Start could not be retried: %+v starts=%d", op, engine.starts)
	}
}

func TestFailedStopIsLeftToReconciliation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		stopped  bool
		observed string
	}{
		{name: "container keeps running", observed: "running"},
		{name: "container stopped but the response was lost", stopped: true, observed: "stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, w, ci := seedRecoveryWorkspace(t, "running", nil)
			engine := &lifecycleEngine{containers: map[int]*runtime.Container{1: &ci}, stop: func(c *runtime.Container) error {
				if tc.stopped {
					c.State = "exited"
				}
				return errors.New("Docker did not confirm the stop")
			}}
			c := &Control{Store: db, Engine: engine}
			op := runOperation(t, c, w.ID, "stop", false)
			reconcileOnce(ctx, c)
			ws, err := db.Workspace(ctx, w.ID)
			if err != nil || op.Status != "failed" || op.Error == "" ||
				ws.Observed != tc.observed || ws.Desired != "stopped" || ws.Error != "" {
				t.Fatalf("failed Stop did not follow Docker's actual state: operation=%+v workspace=%+v err=%v", op, ws, err)
			}
			if tc.stopped {
				return
			}
			if _, _, err := db.ReadyContainer(ctx, w.ID); err != nil {
				t.Fatalf("running Workspace refused interactive access after a failed Stop: %v", err)
			}
		})
	}
}

func TestStopDoesNotAdoptAnUnrecordedContainer(t *testing.T) {
	for _, tc := range []struct {
		name          string
		replacedEarly bool
	}{
		{name: "replaced before Stop", replacedEarly: true},
		{name: "replaced during Stop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, w, ci := seedRecoveryWorkspace(t, "running", nil)
			const replacementID = "unrecorded-container"
			recordedID := ci.ID
			wantStopTarget := recordedID
			if tc.replacedEarly {
				ci.ID = replacementID
				wantStopTarget = ""
			}
			var stopTarget string
			engine := &lifecycleEngine{containers: map[int]*runtime.Container{1: &ci}, stop: func(c *runtime.Container) error {
				stopTarget = c.ID
				c.ID, c.State = replacementID, "exited"
				return nil
			}}
			c := &Control{Store: db, Engine: engine}
			op := runOperation(t, c, w.ID, "stop", false)
			record, err := db.Container(ctx, w.ID, w.Generation)
			if err != nil || record.ID != recordedID || stopTarget != wantStopTarget ||
				op.Status != "failed" || op.Error != runtime.ErrOwnership.Error() {
				t.Fatalf("Stop settled as %s (%s), target %q, recorded ID %q (%v)", op.Status, op.Error, stopTarget, record.ID, err)
			}
			reconcileOnce(ctx, c)
			ws, err := db.Workspace(ctx, w.ID)
			if err != nil || ws.Observed != "error" || ws.Desired != "stopped" {
				t.Fatalf("replacement was not left for reconciliation: %+v %v", ws, err)
			}
		})
	}
}

func TestLifecycleRequiresConfirmedStoppedState(t *testing.T) {
	for _, tc := range []struct {
		kind, state string
		success     bool
	}{
		{kind: "stop", state: "created", success: true},
		{kind: "stop", state: "exited", success: true},
		{kind: "stop", state: "paused"},
		{kind: "stop", state: "restarting"},
		{kind: "stop", state: "dead"},
		{kind: "create", state: "exited", success: true},
		{kind: "create", state: "restarting"},
	} {
		t.Run(tc.kind+"/"+tc.state, func(t *testing.T) {
			ctx := t.Context()
			db, w, ci := seedRecoveryWorkspace(t, "running", nil)
			engine := &lifecycleEngine{
				containers: map[int]*runtime.Container{1: &ci},
				stop: func(c *runtime.Container) error {
					c.State = tc.state
					return nil
				},
			}
			c := &Control{Store: db, Engine: engine}
			var op store.Operation
			if tc.kind == "stop" {
				op = runOperation(t, c, w.ID, tc.kind, false)
			} else {
				w.ID, w.Name, w.Desired = store.ID(), "initially stopped", "stopped"
				engine.containers = map[int]*runtime.Container{}
				queued, err := db.Create(ctx, w, "", "", nil)
				if err != nil {
					t.Fatal(err)
				}
				if !c.operation(ctx) {
					t.Fatal("create was not processed")
				}
				if op, err = db.Operation(ctx, queued.ID); err != nil {
					t.Fatal(err)
				}
			}
			if tc.success {
				ws, err := db.Workspace(ctx, w.ID)
				if err != nil || op.Status != "succeeded" || ws.Observed != "stopped" {
					t.Fatalf("confirmed stop was not recorded: operation=%+v workspace=%+v err=%v", op, ws, err)
				}
			} else if op.Status != "failed" || !strings.Contains(op.Error, tc.state) {
				t.Fatalf("Docker state %q was not rejected: operation=%+v", tc.state, op)
			}
		})
	}
}

func TestLifecycleRemovesVolumesOnlyForResetAndPurge(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		purge  bool
		purged []string
	}{
		{kind: "stop"},
		{kind: "rebuild"},
		{kind: "delete"},
		{kind: "reset", purged: []string{"project volume"}},
		{kind: "delete", purge: true, purged: []string{"all volumes"}},
	} {
		t.Run(fmt.Sprintf("%s purge=%v", tc.kind, tc.purge), func(t *testing.T) {
			db, w, ci := seedRecoveryWorkspace(t, "running", nil)
			engine := &lifecycleEngine{containers: map[int]*runtime.Container{1: &ci}}
			op := runOperation(t, &Control{Store: db, Engine: engine}, w.ID, tc.kind, tc.purge)
			if op.Status != "succeeded" || !slices.Equal(engine.purged, tc.purged) {
				t.Fatalf("%s removed %v, want %v: %+v", tc.kind, engine.purged, tc.purged, op)
			}
		})
	}
}

func TestReplacementRejectsMissingImageBeforeRemovingCurrentResources(t *testing.T) {
	for _, operation := range []string{"rebuild", "reset"} {
		for _, state := range []string{"running", "stopped"} {
			t.Run(operation+"/"+state, func(t *testing.T) {
				ctx := t.Context()
				db, w, ci := seedRecoveryWorkspace(t, state, nil)
				const newDefault = "workspace:next"
				if err := db.SetWorkspaceImage(ctx, newDefault); err != nil {
					t.Fatal(err)
				}
				engine := &lifecycleEngine{
					containers: map[int]*runtime.Container{w.Generation: &ci},
					hasImage:   func(ref string) bool { return ref == newDefault },
				}
				controller := &Control{Store: db, Engine: engine}
				op := runOperation(t, controller, w.ID, operation, false)
				if _, err := controller.Inspect(ctx, w); err != nil || len(engine.purged) != 0 {
					t.Fatalf("replacement touched the existing resources: inspect error=%v purged=%v", err, engine.purged)
				}
				current, err := db.Workspace(ctx, w.ID)
				if err != nil || current.Generation != w.Generation || current.ProjectVolumeRevision != w.ProjectVolumeRevision ||
					current.Observed != state || current.Desired != state {
					t.Fatalf("replacement changed the Workspace: %+v, %v", current, err)
				}
				if op.Status != "failed" || !strings.Contains(op.Error, w.Image) || !strings.Contains(op.Error, "Host") {
					t.Fatalf("expected the operation to report the missing recorded image: %+v", op)
				}
			})
		}
	}
}

func TestInterruptedReplacementRechecksUntaggedImage(t *testing.T) {
	for _, kind := range []string{"rebuild", "reset"} {
		for _, created := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/candidate=%v", kind, created), func(t *testing.T) {
				ctx := t.Context()
				db, w, ci := seedRecoveryWorkspace(t, "running", nil)
				engine := &lifecycleEngine{containers: map[int]*runtime.Container{w.Generation: &ci}}
				op := beginInterruptedReplacement(t, db, w.ID, kind)
				var candidate runtime.Container
				if created {
					var err error
					delete(engine.containers, w.Generation)
					target := spec(w, op.Target)
					target.CreationOperationID = op.ID
					if kind == "reset" {
						target.ProjectVolumeRevision, err = db.AdvanceResetVolume(ctx, op)
						if err != nil {
							t.Fatal(err)
						}
					}
					candidate, err = engine.Ensure(ctx, target)
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := db.RequeueOperations(ctx); err != nil {
					t.Fatal(err)
				}
				engine.hasImage = func(string) bool { return false }
				gateway := &lifecycleGateway{}
				controller := &Control{Store: db, Engine: &credentialEngine{lifecycleEngine: engine}, Gateway: gateway}
				if !controller.operation(ctx) {
					t.Fatal("worker did not replay the replacement")
				}
				result, err := db.Operation(ctx, op.ID)
				if err != nil || len(engine.purged) != 0 {
					t.Fatalf("replacement replay purged the project: %+v, %v, purged=%v", result, err, engine.purged)
				}
				if created {
					current, err := db.Container(ctx, w.ID, op.Target)
					if result.Status != "succeeded" || err != nil || current.ID != candidate.ID {
						t.Fatalf("replacement did not adopt its existing candidate: op=%+v container=%+v err=%v", result, current, err)
					}
				} else {
					current, recorded, err := db.ReadyContainer(ctx, w.ID)
					if result.Status != "failed" || !strings.Contains(result.Error, w.Image) || engine.containers[w.Generation] == nil ||
						err != nil || current.Observed != "running" || current.Generation != w.Generation || recorded.ID != ci.ID {
						t.Fatalf("failed replacement did not leave its old container accessible: op=%+v workspace=%+v record=%+v err=%v", result, current, recorded, err)
					}
					if len(gateway.reconciled) != 1 || gateway.reconciled[0].ID != ci.ID {
						t.Fatalf("gateway was not reconciled for the recovered instance: %+v", gateway.reconciled)
					}
				}
			})
		}
	}
}

func beginInterruptedReplacement(t *testing.T, db *store.Store, workspace, kind string) store.Operation {
	t.Helper()
	ctx := t.Context()
	if _, err := db.Enqueue(ctx, workspace, kind, false, "", ""); err != nil {
		t.Fatal(err)
	}
	op, _, err := db.ClaimOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BeginReplacement(ctx, op); err != nil {
		t.Fatal(err)
	}
	return op
}

func TestInterruptedReplacementVerifiesPreviousContainerAndVolume(t *testing.T) {
	for _, tc := range []struct {
		name, kind, dockerState, observed string
		mismatched, volumeAdvanced        bool
	}{
		{name: "stopped", kind: "rebuild", dockerState: "exited", observed: "stopped"},
		{name: "paused", kind: "reset", dockerState: "paused", observed: "stopped"},
		{name: "missing", kind: "rebuild", observed: "error"},
		{name: "mismatched ID", kind: "reset", dockerState: "running", observed: "error", mismatched: true},
		{name: "unusable container", kind: "rebuild", dockerState: "dead", observed: "error"},
		{name: "advanced Reset volume", kind: "reset", dockerState: "running", observed: "error", volumeAdvanced: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, w, ci := seedRecoveryWorkspace(t, "running", nil)
			engine := &lifecycleEngine{containers: make(map[int]*runtime.Container), hasImage: func(string) bool { return false }}
			if tc.dockerState != "" {
				ci.State = tc.dockerState
				if tc.mismatched {
					ci.ID = "unrecorded-container"
				}
				engine.containers[w.Generation] = &ci
			}
			op := beginInterruptedReplacement(t, db, w.ID, tc.kind)
			if tc.volumeAdvanced {
				if _, err := db.AdvanceResetVolume(ctx, op); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.RequeueOperations(ctx); err != nil {
				t.Fatal(err)
			}
			controller := &Control{Store: db, Engine: engine}
			if !controller.operation(ctx) {
				t.Fatal("worker did not replay the replacement")
			}
			result, err := db.Operation(ctx, op.ID)
			if err != nil || result.Status != "failed" || !strings.Contains(result.Error, w.Image) || len(engine.purged) != 0 {
				t.Fatalf("unexpected replay result: %+v, %v, purged=%v", result, err, engine.purged)
			}
			current, err := db.Workspace(ctx, w.ID)
			if err != nil || current.Observed != tc.observed || current.Paused != (tc.dockerState == "paused") || current.Generation != w.Generation || current.Desired != w.Desired {
				t.Fatalf("unexpected observation after the failed operation: %+v, %v", current, err)
			}
			if _, _, err := db.ReadyContainer(ctx, w.ID); !errors.Is(err, store.ErrBusy) {
				t.Fatalf("workspace unexpectedly accepted interactive access: %v", err)
			}
		})
	}
}

func TestInterruptedReplacementWaitsForHostToVerifyOldContainer(t *testing.T) {
	ctx := t.Context()
	db, w, ci := seedRecoveryWorkspace(t, "running", nil)
	op := beginInterruptedReplacement(t, db, w.ID, "reset")
	if err := db.RequeueOperations(ctx); err != nil {
		t.Fatal(err)
	}
	const serial = "fixture-serial"
	if err := db.SetLocalHostCertificate(ctx, serial); err != nil {
		t.Fatal(err)
	}
	if err := db.Heartbeat(ctx, store.LocalHostID, serial, store.HostReport{Healthy: true, MaxOperations: 1}); err != nil {
		t.Fatal(err)
	}
	engine := &lifecycleEngine{
		containers: map[int]*runtime.Container{w.Generation: &ci},
		hasImage:   func(string) bool { return false },
		inspectErr: runtime.ErrHostUnavailable,
	}
	controller := &Control{Store: db, Agents: reconciliationAgents{engines: map[string]runtime.Engine{store.LocalHostID: engine}}}
	if !controller.operation(ctx) {
		t.Fatal("worker did not replay the replacement")
	}
	result, err := db.Operation(ctx, op.ID)
	if err != nil || result.Status != "queued" || !strings.Contains(result.Error, "could not verify the previous container") || len(engine.purged) != 0 {
		t.Fatalf("worker did not preserve the operation for a later verification: %+v, %v, purged=%v", result, err, engine.purged)
	}
}

func TestInterruptedReplacementRetriesUnverifiedStartWhenHostDisconnects(t *testing.T) {
	ctx := t.Context()
	db, w, ci := seedRecoveryWorkspace(t, "running", nil)
	observed, err := db.Workspace(ctx, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Observe(ctx, observed, "error", "Start outcome is unknown", false, true); err != nil {
		t.Fatal(err)
	}
	op := beginInterruptedReplacement(t, db, w.ID, "reset")
	if err := db.RequeueOperations(ctx); err != nil {
		t.Fatal(err)
	}
	const serial = "fixture-serial"
	if err := db.SetLocalHostCertificate(ctx, serial); err != nil {
		t.Fatal(err)
	}
	if err := db.Heartbeat(ctx, store.LocalHostID, serial, store.HostReport{Healthy: true, MaxOperations: 1}); err != nil {
		t.Fatal(err)
	}
	engine := &lifecycleEngine{
		containers: map[int]*runtime.Container{w.Generation: &ci},
		hasImage:   func(string) bool { return false },
		sshKeyErr:  runtime.ErrHostUnavailable,
	}
	controller := &Control{Store: db, Agents: reconciliationAgents{engines: map[string]runtime.Engine{store.LocalHostID: engine}}}
	if !controller.operation(ctx) {
		t.Fatal("worker did not replay the replacement")
	}
	result, err := db.Operation(ctx, op.ID)
	if err != nil || result.Status != "queued" || !strings.Contains(result.Error, "SSH readiness") || len(engine.purged) != 0 {
		t.Fatalf("worker did not preserve the operation for SSH verification: %+v, %v, purged=%v", result, err, engine.purged)
	}
	observed, err = db.Workspace(ctx, w.ID)
	if err != nil || !observed.StartUnverified || observed.Observed != "rebuilding" || observed.Generation != w.Generation {
		t.Fatalf("retry lost the unverified start or the old generation: %+v, %v", observed, err)
	}
}

func TestRestartedResetDoesNotPurgeTheNewProjectVolume(t *testing.T) {
	ctx := t.Context()
	db, w, ci := seedRecoveryWorkspace(t, "running", nil)
	engine := &lifecycleEngine{containers: map[int]*runtime.Container{1: &ci}}
	c := &Control{Store: db, Engine: engine}
	op, err := db.Enqueue(ctx, w.ID, "reset", false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	worker, stop := context.WithCancel(ctx)
	defer stop()
	// The control plane exits after the purge, before the replacement exists.
	engine.ensure = func() error { stop(); return worker.Err() }
	c.operation(worker)
	pending, err := db.Operation(ctx, op.ID)
	if err != nil || pending.Status != "running" || !slices.Equal(engine.purged, []string{"project volume"}) {
		t.Fatalf("Reset did not reach the replay boundary: %+v purged=%v err=%v", pending, engine.purged, err)
	}
	if err := db.RequeueOperations(ctx); err != nil {
		t.Fatal(err)
	}
	engine.ensure = nil
	if !c.operation(ctx) {
		t.Fatal("restart did not replay the Reset")
	}
	done, err := db.Operation(ctx, op.ID)
	if err != nil || done.Status != "succeeded" || len(engine.purged) != 1 {
		t.Fatalf("replayed Reset purged the reinitialized project volume: %+v purged=%v err=%v", done, engine.purged, err)
	}
	ws, err := db.Workspace(ctx, w.ID)
	if err != nil || ws.Generation != op.Target || ws.Observed != "running" {
		t.Fatalf("replayed Reset did not finish on its original generation: %+v %v", ws, err)
	}
}

type lifecycleVolumeEngine struct {
	*lifecycleEngine
	projects  map[int]string
	sshVolume string
	delayNext func(func())
}

func (e *lifecycleVolumeEngine) Purge(_ context.Context, s runtime.Spec, purgeAll bool) error {
	remove := func() {
		delete(e.projects, s.ProjectVolumeRevision)
		if purgeAll {
			e.sshVolume = ""
		}
	}
	if delay := e.delayNext; delay != nil {
		e.delayNext = nil
		delay(remove)
		return runtime.ErrHostUnavailable
	}
	remove()
	return nil
}

func (e *lifecycleVolumeEngine) Ensure(ctx context.Context, s runtime.Spec) (runtime.Container, error) {
	ci, err := e.lifecycleEngine.Ensure(ctx, s)
	if err != nil {
		return ci, err
	}
	if _, ok := e.projects[s.ProjectVolumeRevision]; !ok {
		e.projects[s.ProjectVolumeRevision] = "fresh project"
	}
	if e.sshVolume == "" {
		e.sshVolume = ci.ID
	}
	return ci, nil
}

func TestDelayedResetPurgeCannotRemoveReplacement(t *testing.T) {
	ctx := t.Context()
	db, w, ci := seedRecoveryWorkspace(t, "running", nil)
	worker, stop := context.WithCancel(ctx)
	defer stop()
	var delayed func()
	engine := &lifecycleVolumeEngine{
		lifecycleEngine: &lifecycleEngine{containers: map[int]*runtime.Container{1: &ci}},
		projects:        map[int]string{0: "old project"},
		delayNext:       func(remove func()) { delayed = remove; stop() },
	}
	c := &Control{Store: db, Engine: engine}
	op, err := db.Enqueue(ctx, w.ID, "reset", false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	c.operation(worker)
	if delayed == nil {
		t.Fatal("reset did not issue its purge")
	}
	if err := db.RequeueOperations(ctx); err != nil {
		t.Fatal(err)
	}
	if !c.operation(ctx) {
		t.Fatal("restarted worker did not resume the reset")
	}
	done, err := db.Operation(ctx, op.ID)
	if err != nil || done.Status != "succeeded" {
		t.Fatalf("reset after disconnect: %+v %v", done, err)
	}
	delayed()
	reset, err := db.Workspace(ctx, w.ID)
	if err != nil || len(engine.projects) != 1 || engine.projects[reset.ProjectVolumeRevision] != "fresh project" {
		t.Fatalf("delayed Docker delete removed the replacement: workspace=%+v projects=%v err=%v", reset, engine.projects, err)
	}
	engine.projects[reset.ProjectVolumeRevision] = "user data"
	rebuilt := runOperation(t, c, w.ID, "rebuild", false)
	if rebuilt.Status != "succeeded" || len(engine.projects) != 1 || engine.projects[reset.ProjectVolumeRevision] != "user data" {
		t.Fatalf("rebuild changed the project volume: %+v %v", rebuilt, engine.projects)
	}
}

func TestRetainedVolumePurgeAfterReset(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "volumes.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	w := store.Workspace{ID: store.ID(), Name: "volumes", Image: "fixture", Branch: "main",
		CPU: 500, Memory: 512, Disk: 1024, Desired: "running"}
	engine := &lifecycleVolumeEngine{
		lifecycleEngine: &lifecycleEngine{containers: make(map[int]*runtime.Container)},
		projects:        make(map[int]string),
	}
	c := &Control{Store: db, Engine: engine}
	complete := func(op store.Operation) {
		t.Helper()
		if !c.operation(ctx) {
			t.Fatalf("worker did not process %s", op.Type)
		}
		if done, err := db.Operation(ctx, op.ID); err != nil || done.Status != "succeeded" {
			t.Fatalf("%s did not succeed: %+v, %v", op.Type, done, err)
		}
	}
	create, err := db.Create(ctx, w, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	complete(create)
	sshVolume := engine.sshVolume
	if sshVolume == "" || len(engine.projects) != 1 {
		t.Fatalf("Create did not initialize both volumes: projects=%v ssh=%q", engine.projects, sshVolume)
	}
	engine.projects[0] = "original project"

	if op := runOperation(t, c, w.ID, "reset", false); op.Status != "succeeded" {
		t.Fatalf("Reset failed: %+v", op)
	}
	current, err := db.Workspace(ctx, w.ID)
	if err != nil || current.ProjectVolumeRevision == 0 || len(engine.projects) != 1 ||
		engine.projects[current.ProjectVolumeRevision] != "fresh project" || engine.sshVolume != sshVolume {
		t.Fatalf("Reset did not replace only the project volume: revision=%d projects=%v ssh=%q err=%v",
			current.ProjectVolumeRevision, engine.projects, engine.sshVolume, err)
	}
	engine.projects[current.ProjectVolumeRevision] = "retained project"
	if op := runOperation(t, c, w.ID, "delete", false); op.Status != "succeeded" {
		t.Fatalf("Delete failed: %+v", op)
	}
	rows, err := db.HostRetainedVolumes(ctx, create.HostID)
	if err != nil || len(rows) != 1 || rows[0].WorkspaceID != w.ID || rows[0].ReservedDiskBytes != w.Disk ||
		len(engine.projects) != 1 || engine.projects[current.ProjectVolumeRevision] != "retained project" || engine.sshVolume != sshVolume {
		t.Fatalf("Delete did not retain both volumes and their reservation: rows=%+v projects=%v ssh=%q err=%v",
			rows, engine.projects, engine.sshVolume, err)
	}
	host, err := db.Host(ctx, create.HostID)
	if err != nil || host.Reserved.Disk != w.Disk {
		t.Fatalf("Delete did not retain the Host disk reservation: reserved=%d err=%v", host.Reserved.Disk, err)
	}

	purge, err := db.EnqueueRetainedVolumePurge(ctx, create.HostID, w.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	complete(purge)
	rows, err = db.HostRetainedVolumes(ctx, create.HostID)
	if err != nil || len(rows) != 0 || len(engine.projects) != 0 || engine.sshVolume != "" {
		t.Fatalf("cleanup did not remove both volumes and the inventory entry: rows=%+v projects=%v ssh=%q err=%v",
			rows, engine.projects, engine.sshVolume, err)
	}
	host, err = db.Host(ctx, create.HostID)
	if err != nil || host.Reserved.Disk != 0 {
		t.Fatalf("cleanup did not release the Host disk reservation: reserved=%d err=%v", host.Reserved.Disk, err)
	}
}

// createFailureEngine also reports whether a failed Create left Docker objects
// behind, as the Docker engine does.
type createFailureEngine struct {
	*lifecycleEngine
	run       func() (int, error)
	artifacts func() (bool, error)
}

func (e createFailureEngine) Run(ctx context.Context, id string, exec runtime.Exec) (int, error) {
	if e.run != nil {
		return e.run()
	}
	return e.lifecycleEngine.Run(ctx, id, exec)
}

func (e createFailureEngine) NoWorkspaceArtifacts(context.Context, runtime.Spec) (bool, error) {
	return e.artifacts()
}

func TestReplacementCannotAdoptAnotherContainerAfterInit(t *testing.T) {
	db, w, ci := seedRecoveryWorkspace(t, "running", nil)
	engine := createFailureEngine{lifecycleEngine: &lifecycleEngine{containers: map[int]*runtime.Container{1: &ci}}}
	engine.run = func() (int, error) {
		other := *engine.containers[2]
		other.ID = "different-container"
		engine.containers[2] = &other
		return 0, nil
	}
	op := runOperation(t, &Control{Store: db, Engine: engine}, w.ID, "rebuild", false)
	if op.Status != "failed" || !strings.Contains(op.Error, runtime.ErrOwnership.Error()) {
		t.Fatalf("replacement result = %s %q, want ownership failure", op.Status, op.Error)
	}
	if _, err := db.Container(t.Context(), w.ID, 2); !errors.Is(err, store.ErrMissing) {
		t.Fatalf("unexpected replacement record: %v", err)
	}
	if other := engine.containers[2]; other == nil || other.ID != "different-container" {
		t.Fatal("failure cleanup removed the replacement container")
	}
}

type recoveryFailureEngine struct {
	*lifecycleEngine
	remaining bool
}

func (e recoveryFailureEngine) NoWorkspaceArtifacts(_ context.Context, s runtime.Spec) (bool, error) {
	// A failed Reset can leave only the new project volume, not the retired one.
	return !e.remaining || s.ProjectVolumeRevision == 0, nil
}

func TestRecoverySettlesReacquiredCapacity(t *testing.T) {
	for _, tc := range []struct {
		kind      string
		remaining bool
	}{
		{"rebuild", false}, {"reset", false}, {"reset", true},
	} {
		t.Run(fmt.Sprintf("%s/remaining=%v", tc.kind, tc.remaining), func(t *testing.T) {
			ctx := t.Context()
			db, err := store.Open(ctx, filepath.Join(t.TempDir(), "recovery.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := db.SetLocalHostCertificate(ctx, "fixture"); err != nil {
				t.Fatal(err)
			}
			w := store.Workspace{ID: store.ID(), Name: "first", HostID: store.LocalHostID, Image: "fixture",
				Branch: "main", CPU: 500, Memory: 512, Disk: 1 << 30, Desired: "running"}
			report := store.HostReport{Healthy: true, MaxOperations: 1, CPU: w.CPU, Memory: w.Memory << 20,
				Images: []store.ImageStatus{{Image: w.Image, Ready: true}}}
			if err := db.Heartbeat(ctx, w.HostID, "fixture", report); err != nil {
				t.Fatal(err)
			}
			if _, err := db.SetHostDisk(ctx, w.HostID, w.Disk); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Create(ctx, w, "", "", nil); err != nil {
				t.Fatal(err)
			}
			engine := recoveryFailureEngine{lifecycleEngine: &lifecycleEngine{ensure: func() error {
				return errors.New("provision failed after image preflight")
			}}, remaining: tc.remaining}
			c := &Control{Store: db, Engine: engine}
			if !c.operation(ctx) {
				t.Fatal("create was not processed")
			}
			if r, err := db.WorkspaceReservation(ctx, w.ID); err != nil || r.Status != "released" {
				t.Fatalf("clean create: %s %v", r.Status, err)
			}
			op := runOperation(t, c, w.ID, tc.kind, false)
			if op.Status != "failed" || op.Error != "provision failed after image preflight" {
				t.Fatalf("unexpected failure: %+v", op)
			}
			next := w
			next.ID, next.Name = store.ID(), "second"
			_, err = db.Create(ctx, next, "", "", nil)
			if tc.remaining {
				var capacity *store.CapacityError
				if !errors.As(err, &capacity) {
					t.Fatalf("remaining volume did not hold capacity: %v", err)
				}
			} else if err != nil {
				t.Fatalf("empty recovery blocked the next placement: %v", err)
			}
		})
	}
}

func TestFailedCreateSettlesReservation(t *testing.T) {
	missingImage := func(string) bool { return false }
	for _, tc := range []struct {
		name      string
		agent     bool
		hasImage  func(string) bool
		run       func() (int, error)
		artifacts func() (bool, error)
		status    string // operation status after the worker handled the failure
		released  bool
		candidate bool // the failed candidate container still exists
	}{
		{name: "nothing was created", hasImage: missingImage,
			artifacts: func() (bool, error) { return true, nil }, status: "failed", released: true},
		{name: "volumes remain after initialization failed", run: func() (int, error) { return 1, nil },
			artifacts: func() (bool, error) { return false, nil }, status: "failed"},
		{name: "the Host cannot confirm what exists", agent: true, hasImage: missingImage,
			artifacts: func() (bool, error) { return false, runtime.ErrHostUnavailable }, status: "queued"},
		{name: "the Host disconnected during initialization", agent: true,
			run:       func() (int, error) { return 0, runtime.ErrHostUnavailable },
			artifacts: func() (bool, error) { t.Error("an unconfirmed outcome was checked for leftovers"); return false, nil },
			status:    "queued", candidate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, err := store.Open(ctx, filepath.Join(t.TempDir(), "create.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			w := store.Workspace{ID: store.ID(), Name: "create", Image: "fixture", Branch: "main",
				CPU: 500, Memory: 512, Disk: 1 << 30, Desired: "running"}
			op, err := db.Create(ctx, w, "", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			engine := createFailureEngine{lifecycleEngine: &lifecycleEngine{containers: map[int]*runtime.Container{}, hasImage: tc.hasImage},
				run: tc.run, artifacts: tc.artifacts}
			c := &Control{Store: db, Engine: engine}
			if tc.agent {
				const serial = "fixture-serial"
				if err := db.SetLocalHostCertificate(ctx, serial); err != nil {
					t.Fatal(err)
				}
				if err := db.Heartbeat(ctx, store.LocalHostID, serial, store.HostReport{Healthy: true, MaxOperations: 1}); err != nil {
					t.Fatal(err)
				}
				c = &Control{Store: db, Agents: reconciliationAgents{engines: map[string]runtime.Engine{store.LocalHostID: engine}}}
			}
			if !c.operation(ctx) {
				t.Fatal("the Create was not processed")
			}
			result, err := db.Operation(ctx, op.ID)
			if err != nil || result.Status != tc.status || result.Target != op.Target {
				t.Fatalf("operation after the failed Create: %+v, %v", result, err)
			}
			if tc.status == "queued" && !strings.HasPrefix(result.Error, "Waiting to confirm the operation outcome") {
				t.Fatalf("requeued Create did not explain the wait: %q", result.Error)
			}
			reservation, err := db.WorkspaceReservation(ctx, w.ID)
			if err != nil {
				t.Fatal(err)
			}
			host, err := db.Host(ctx, store.LocalHostID)
			if err != nil {
				t.Fatal(err)
			}
			want := store.Resources{CPU: 500, Memory: 512 << 20, Disk: 1 << 30}
			if tc.released {
				want = store.Resources{}
			}
			if (reservation.Status == "released") != tc.released || host.Reserved != want {
				t.Fatalf("reservation %s with Host reserved %+v, want released=%v and %+v", reservation.Status, host.Reserved, tc.released, want)
			}
			if got := len(engine.containers) != 0; got != tc.candidate {
				t.Fatalf("failed candidate kept=%v, want %v", got, tc.candidate)
			}
		})
	}
}
