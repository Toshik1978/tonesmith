package auth

// CommonPasswordCount exposes the size of the loaded common-password list to the external tests.
func CommonPasswordCount(p *PasswordPolicy) int {
	return len(p.common)
}

// TakeEveryPlace leaves h no place to hash or verify a password, until the returned function gives the places back.
func TakeEveryPlace(h *Hasher) func() {
	for range cap(h.places) {
		h.places <- struct{}{}
	}

	return func() {
		for range cap(h.places) {
			<-h.places
		}
	}
}

// CheckWait is how long a password waits for its turn.
const CheckWait = checkWait

// DummyHash is the hash that stands in when a sign-in has no stored one to verify.
func DummyHash(s *PasswordSignIn) string {
	return s.dummyHash
}
