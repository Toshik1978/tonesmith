package passkey_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// spoil changes the device or its answer so that the answer is refused.
type spoil struct {
	device func(d *device)
	answer func(tb testing.TB, answer json.RawMessage) json.RawMessage
}

func (s spoil) apply(t *testing.T, d device, answer func(device) json.RawMessage) json.RawMessage {
	t.Helper()

	if s.device != nil {
		s.device(&d)
	}

	if s.answer == nil {
		return answer(d)
	}

	return s.answer(t, answer(d))
}

// refusals are the answers of a device that do not hold, by the cause that the error of each names. They hold for an
// addition and for a sign-in.
func refusals() map[string]spoil {
	return map[string]spoil{
		"the answer cannot be read": {answer: testutil.WithBrokenClientData},
		"the answer was made on a page of another origin": {device: func(d *device) {
			d.rp.Origin = "https://" + testutil.PasskeyAnswerMarker + ".example.net"
		}},
		"the answer was made for another host name": {device: func(d *device) { d.rp.ID = "other.example.com" }},
		"the device did not verify the person":      {device: func(d *device) { d.options.UserNotVerified = true }},
	}
}

// requireCause checks that err refuses the answer for cause and quotes nothing of the answer: the cause is one of the
// service's own texts, and the whole of what follows the refusal.
func requireCause(t *testing.T, err error, cause string) {
	t.Helper()

	requireError(t, err, passkey.ErrRefused)

	if !strings.HasSuffix(err.Error(), passkey.ErrRefused.Error()+": "+cause) ||
		strings.Contains(err.Error(), testutil.PasskeyAnswerMarker) || errors.Unwrap(err) == nil {
		t.Errorf("error = %q, want the cause %q and nothing of the answer", err, cause)
	}
}

func TestARefusedAdditionNamesItsCauseInItsOwnWords(t *testing.T) {
	t.Parallel()

	cases := refusals()
	cases["the answer does not verify"] = spoil{answer: testutil.WithBrokenCertificate}

	for cause, spoiled := range cases {
		t.Run(cause, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			ceremony := f.start(t, f.ada)
			answer := spoiled.apply(t, newDevice(), func(d device) json.RawMessage {
				return d.create(t, ceremony.Options)
			})

			_, err := f.finish(f.ada, ceremony.ID, laptop, answer)
			requireCause(t, err, cause)
		})
	}
}

func TestARefusedSignInNamesItsCauseInItsOwnWords(t *testing.T) {
	t.Parallel()

	cases := refusals()
	cases["the answer does not verify"] = spoil{
		device: func(d *device) { d.credential.Key = newDevice().credential.Key },
	}

	for cause, spoiled := range cases {
		t.Run(cause, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			d := newDevice()
			f.add(t, f.ada, d, laptop)
			ceremony := f.startSignIn(t, testClient())
			answer := spoiled.apply(t, d, func(d device) json.RawMessage {
				return d.get(t, ceremony.Options, f.ada.UserID)
			})

			_, err := f.finishSignIn(ceremony.ID, answer)
			requireCause(t, err, cause)
		})
	}
}

// An answer to the challenge of another ceremony says so.
func TestAnAnswerToAnotherChallengeIsNamed(t *testing.T) {
	t.Parallel()

	const cause = "the answer is to another challenge"

	f := newFixture(t)
	d := newDevice()
	f.add(t, f.ada, d, laptop)

	first, second := f.startSignIn(t, testClient()), f.startSignIn(t, testClient())
	_, err := f.finishSignIn(first.ID, d.get(t, second.Options, f.ada.UserID))
	requireCause(t, err, cause)

	addition, other := f.start(t, f.ada), f.start(t, f.session(t, f.ada.UserID))
	_, err = f.finish(f.ada, addition.ID, laptop, newDevice().create(t, other.Options))
	requireCause(t, err, cause)
}
