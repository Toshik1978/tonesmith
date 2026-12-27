package settings

// This file holds the guards of settings, rules that other parts of the service keep on the changes of a setting, and
// their effects, which keep what those parts hold in step with a setting.

import (
	"context"

	"github.com/Toshik1978/tonesmith/internal/store"
)

// Change is a change of one setting as a [Guard] checks it, before it is stored.
type Change struct {
	// Actor makes the change.
	Actor Actor
	// Scope and Key name the setting; for a pattern declaration Key is the key with its slug filled in.
	Scope Scope
	Key   string
	// Value is the value in effect after the change: the new value, or the default when the stored value is
	// removed; nil when there is none. It is a string, a bool or an int64, and always nil for a secret, so no guard
	// sees a secret.
	Value any
}

// Guard keeps changes of one setting within a rule that another part of the service owns, such as which settings
// may be turned off while something else is true.
type Guard struct {
	// Scope and Key name the setting the guard checks: exactly that key, never a pattern.
	Scope Scope
	Key   string
	// Check runs for every Put and Delete of the setting, in the transaction of the change and before it is
	// stored, once the actor and the value have been accepted. It may lock and read in tx, so that what it decides
	// on stays true until the change commits. An error refuses the change: nothing is stored or recorded, and the
	// error is returned wrapped.
	Check func(ctx context.Context, tx store.Tx, change Change) error
}

// guardRef names the setting of a guard.
type guardRef struct {
	scope Scope
	key   string
}

// check runs the guards of the setting change names, in tx, and returns the first refusal. A guarded setting without
// a guard here keeps its default: it returns [ErrUnguarded] for any other value.
func (s *Service) check(ctx context.Context, tx store.Tx, change Change) error {
	guards := s.guards[guardRef{scope: change.Scope, key: change.Key}]
	if decl, found := s.registry.Lookup(change.Scope, change.Key); found && len(guards) == 0 &&
		decl.Guarded && change.Value != decl.Default {
		return ErrUnguarded
	}

	for _, guard := range guards {
		if err := guard(ctx, tx, change); err != nil {
			return err
		}
	}

	return nil
}

// Effect keeps what another part of the service holds in step with one setting.
type Effect struct {
	// Scope and Key name the setting the effect follows: exactly that key, never a pattern.
	Scope Scope
	Key   string
	// Follow runs for every Put and Delete of the setting that changed what is stored, in the transaction of the
	// change and after it is stored. An error undoes the change: nothing is stored or recorded, and the error is
	// returned wrapped.
	Follow func(ctx context.Context, tx store.Tx, change Change) error
}

// follow runs the effects of the setting change names, in tx, after it is stored, and returns the first failure.
func (s *Service) follow(ctx context.Context, tx store.Tx, change Change) error {
	for _, effect := range s.effects[guardRef{scope: change.Scope, key: change.Key}] {
		if err := effect(ctx, tx, change); err != nil {
			return err
		}
	}

	return nil
}
