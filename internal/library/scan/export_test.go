package scan

// What the system says when a file cannot be written or linked, which a test cannot provoke everywhere.

func Refusal(err error) error { return refusal(err) }

func LinkRefusal(err error) error { return linkRefusal(err) }
