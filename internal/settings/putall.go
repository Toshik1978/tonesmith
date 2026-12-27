package settings

// This file holds the change of several instance settings at once, all of them or none.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/store"
)

// Write is the change of one setting among several ([Service.PutAll]).
type Write struct {
	// Key names the setting.
	Key string
	// Value is the new value as JSON; nil removes the stored value, so that the default applies again.
	Value json.RawMessage
}

// RefusedValue is a change that [Service.PutAll] refused for its value.
type RefusedValue struct {
	// Key names the setting.
	Key string
	// Reason is what is wrong, as in [InvalidValueError].
	Reason string
}

// InvalidValuesError names every change of a [Service.PutAll] whose value was refused. It matches ErrInvalidValue.
type InvalidValuesError struct {
	// Refused are the refused changes in the order they were given; there is at least one.
	Refused []RefusedValue
}

// Error returns the message of ErrInvalidValue followed by each key with its reason, never a value.
func (e *InvalidValuesError) Error() string {
	reasons := make([]string, len(e.Refused))
	for i, refused := range e.Refused {
		reasons[i] = refused.Key + ": " + refused.Reason
	}

	return ErrInvalidValue.Error() + ": " + strings.Join(reasons, "; ")
}

// Unwrap returns ErrInvalidValue, so that errors.Is matches every refused value.
func (e *InvalidValuesError) Unwrap() error { return ErrInvalidValue }

// pendingWrite is an accepted change of [Service.PutAll], ready to be stored.
type pendingWrite struct {
	// index is the place of the change among those that were given.
	index int
	key   string
	owner uuid.UUID
	decl  Declaration
	// put is the value to store; nil brings the default back.
	put *pendingPut
}

// PutAll makes several changes of instance settings in one transaction, all of them or none, and returns the settings
// in the order of writes. Each change runs the guards and effects of its setting and records its own security event, as
// [Service.Put] and [Service.Delete] do. It returns [ErrForbidden] when the actor may not change the instance settings,
// [ErrUnknownSetting] when a key is not a fixed key declared for the instance, an [InvalidValuesError] that names every
// value that does not fit, every key named twice and every secret, which is saved on its own, and the refusal of a
// [Guard].
func (s *Service) PutAll(ctx context.Context, actor Actor, writes []Write) ([]View, error) {
	pending, err := s.prepareAll(actor, writes)
	if err != nil {
		return nil, err
	}

	// Two groups with the same settings lock their rows in one order, so neither waits for the other forever.
	slices.SortFunc(pending, func(a, b pendingWrite) int { return cmp.Compare(a.key, b.key) })

	views := make([]View, len(writes))

	err = s.db.InTx(ctx, func(tx store.Tx) error {
		for i := range pending {
			change := &pending[i]

			stored, txErr := s.storeWrite(ctx, tx, actor, change)
			if txErr != nil {
				return fmt.Errorf("setting %s: %w", change.key, txErr)
			}

			views[change.index] = stored
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("changing several settings: %w", err)
	}

	return views, nil
}

// prepareAll checks every change of writes and returns them ready to be stored, or what is wrong with them.
func (s *Service) prepareAll(actor Actor, writes []Write) ([]pendingWrite, error) {
	if _, err := authorize(actor, ScopeInstance); err != nil {
		return nil, err
	}

	pending := make([]pendingWrite, 0, len(writes))
	seen := make(map[string]bool, len(writes))

	var refused []RefusedValue

	for i, write := range writes {
		if seen[write.Key] {
			refused = append(refused, RefusedValue{Key: write.Key, Reason: "named twice"})

			continue
		}

		seen[write.Key] = true

		change, err := s.prepareWrite(actor, write)
		if invalid, ok := errors.AsType[*InvalidValueError](err); ok {
			refused = append(refused, RefusedValue{Key: write.Key, Reason: invalid.Reason})

			continue
		}

		if err != nil {
			return nil, err
		}

		change.index = i
		pending = append(pending, change)
	}

	if len(refused) > 0 {
		return nil, &InvalidValuesError{Refused: refused}
	}

	return pending, nil
}

// prepareWrite checks one change of [Service.PutAll].
func (s *Service) prepareWrite(actor Actor, write Write) (pendingWrite, error) {
	if err := s.refusePattern(actor, ScopeInstance, write.Key); err != nil {
		return pendingWrite{}, err
	}

	owner, decl, err := s.resolve(actor, ScopeInstance, write.Key)
	if err != nil {
		return pendingWrite{}, err
	}

	if decl.Secret() {
		return pendingWrite{}, invalidValue("a secret is saved on its own")
	}

	change := pendingWrite{key: write.Key, owner: owner, decl: decl}
	if write.Value == nil {
		return change, nil
	}

	put, err := s.buildPut(actor, decl, owner, write.Key, write.Value)
	if err != nil {
		return pendingWrite{}, err
	}

	change.put = &put

	return change, nil
}

// storeWrite makes change in tx and returns the setting after it.
func (s *Service) storeWrite(ctx context.Context, tx store.Tx, actor Actor, change *pendingWrite) (View, error) {
	if change.put != nil {
		return s.storePut(ctx, tx, actor, *change.put)
	}

	if err := s.remove(ctx, tx, actor, change.decl, change.owner, change.key); err != nil {
		return View{}, err
	}

	return view(change.decl, change.key, nil), nil
}
