package settings_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/settings"
)

func write(key, value string) settings.Write {
	return settings.Write{Key: key, Value: json.RawMessage(value)}
}

func TestPutAllStoresEveryChangeAndRecordsEachWithItsKeyOnly(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	put(t, f.service, f.admin, settings.ScopeInstance, "ui.region", `"west"`)

	views, err := f.service.PutAll(context.Background(), f.admin, []settings.Write{
		write("ui.title", `"Hello"`), {Key: "ui.region"},
	})
	if err != nil {
		t.Fatalf("PutAll: %v", err)
	}

	if len(views) != 2 {
		t.Fatalf("%d views, want one for each change", len(views))
	}

	now := changedAt()
	requireView(t, "the title", views[0], settings.View{
		Key: "ui.title", Type: settings.TypeString, Value: "Hello", Set: true, UpdatedAt: &now,
	})
	requireView(t, "the region", views[1], settings.View{Key: "ui.region", Type: settings.TypeString, Value: "north"})
	requireView(t, "the stored title", get(t, f.service, f.admin, settings.ScopeInstance, "ui.title"), views[0])
	requireView(t, "the stored region", get(t, f.service, f.admin, settings.ScopeInstance, "ui.region"), views[1])

	details := make([]string, 0, 3)
	for _, event := range f.events(t) {
		details = append(details, event.Detail)
	}

	slices.Sort(details)

	want := []string{`{"key": "ui.region"}`, `{"key": "ui.region"}`, `{"key": "ui.title"}`}
	if !slices.Equal(details, want) {
		t.Errorf("events = %v, want one with the key only for each change: %v", details, want)
	}
}

func TestPutAllRecordsNothingForADefaultThatApplies(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	if _, err := f.service.PutAll(context.Background(), f.admin, []settings.Write{{Key: "ui.region"}}); err != nil {
		t.Fatalf("PutAll: %v", err)
	}

	if events := f.events(t); len(events) != 0 {
		t.Errorf("events = %+v, want none", events)
	}
}

func TestPutAllStoresNothingWhenValuesAreRefusedAndNamesEachOfThem(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	for _, tc := range []struct {
		name   string
		writes []settings.Write
		want   []settings.RefusedValue
	}{
		{
			"values that do not fit",
			[]settings.Write{write("ui.title", `"longer than ten"`), write("ui.region", `80`)},
			[]settings.RefusedValue{
				{Key: "ui.title", Reason: "longer than 10 characters"}, {Key: "ui.region", Reason: "expected a string"},
			},
		},
		{
			"a secret beside a value that fits",
			[]settings.Write{write("ui.title", `"Hello"`), write("ui.hook", `"`+hookValue+`"`)},
			[]settings.RefusedValue{{Key: "ui.hook", Reason: "a secret is saved on its own"}},
		},
		{
			"a setting named twice",
			[]settings.Write{write("ui.title", `"Hello"`), write("ui.title", `"Bye"`)},
			[]settings.RefusedValue{{Key: "ui.title", Reason: "named twice"}},
		},
	} {
		_, err := f.service.PutAll(context.Background(), f.admin, tc.writes)

		refused, ok := errors.AsType[*settings.InvalidValuesError](err)
		if !ok || !errors.Is(err, settings.ErrInvalidValue) {
			t.Fatalf("%s: PutAll = %v, want an InvalidValuesError", tc.name, err)
		}

		if !slices.Equal(refused.Refused, tc.want) {
			t.Errorf("%s: refused %+v, want %+v", tc.name, refused.Refused, tc.want)
		}

		if strings.Contains(err.Error(), "longer than ten") || strings.Contains(err.Error(), hookValue) {
			t.Errorf("%s: the error repeats a value: %v", tc.name, err)
		}
	}

	if rows, events := f.rowCount(t), f.events(t); rows != 0 || len(events) != 0 {
		t.Errorf("%d settings and %d events stored by refused changes, want none", rows, len(events))
	}
}

func TestPutAllStoresNothingWhenAGuardRefusesOneChange(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	service, _ := f.guardedService(t)

	// The changes are stored in the order of their keys, so the refused title comes after the region.
	put(t, service, f.admin, settings.ScopeInstance, "ui.title", `"Hello"`)
	eventsBefore := len(f.events(t))

	_, err := service.PutAll(context.Background(), f.admin, []settings.Write{
		{Key: "ui.title"}, write("ui.region", `"west"`),
	})
	if !errors.Is(err, errDefaultTitle) {
		t.Fatalf("PutAll = %v, want the refusal of the guard", err)
	}

	if region := get(t, service, f.admin, settings.ScopeInstance, "ui.region"); region.Set {
		t.Errorf("ui.region = %v, want it as it was", region.Value)
	}

	if n := len(f.events(t)); n != eventsBefore {
		t.Errorf("%d events recorded by refused changes, want none", n-eventsBefore)
	}
}

func TestPutAllRefusesUnknownKeysAndThoseWhoAreNoAdministrator(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	for _, key := range []string{"ui.missing", "ui.theme", "hook.acme.url", botKey} {
		_, err := f.service.PutAll(context.Background(), f.admin, []settings.Write{
			write("ui.title", `"Hello"`), write(key, `"x"`),
		})
		if !errors.Is(err, settings.ErrUnknownSetting) {
			t.Errorf("PutAll with %s = %v, want ErrUnknownSetting", key, err)
		}
	}

	_, err := f.service.PutAll(context.Background(), f.ada, []settings.Write{write("ui.missing", `"x"`)})
	if !errors.Is(err, settings.ErrForbidden) {
		t.Errorf("PutAll of a user = %v, want ErrForbidden, whatever the key", err)
	}

	if n := f.rowCount(t); n != 0 {
		t.Errorf("%d settings stored, want none", n)
	}
}

func TestPutAllOfTheSameKeysInAnotherOrderDoesNotDeadlock(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	groups := [][]settings.Write{
		{write("ui.title", `"one"`), write("ui.region", `"one"`)},
		{write("ui.region", `"two"`), write("ui.title", `"two"`)},
	}

	var wait sync.WaitGroup

	for i := range 40 {
		wait.Go(func() {
			if _, err := f.service.PutAll(context.Background(), f.admin, groups[i%2]); err != nil {
				t.Errorf("PutAll: %v", err)
			}
		})
	}

	wait.Wait()

	title := get(t, f.service, f.admin, settings.ScopeInstance, "ui.title")
	if region := get(t, f.service, f.admin, settings.ScopeInstance, "ui.region"); region.Value != title.Value {
		t.Errorf("title %v and region %v, want both of one group", title.Value, region.Value)
	}
}
