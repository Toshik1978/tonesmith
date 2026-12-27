package secrets

// AssociatedData exposes what a binding authenticates, so that tests can prove that no two bindings share it.
func AssociatedData(binding Binding) []byte { return binding.associatedData() }

// CheckAssociatedData exposes what the key check of a key authenticates, so that tests can prove that no binding
// shares it.
func CheckAssociatedData(keyID string) []byte { return checkAssociatedData(keyID) }
