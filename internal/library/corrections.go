package library

// The fields of an entry that a user can correct, by their names in the API.
const (
	FieldKind        = "kind"
	FieldTitle       = "title"
	FieldPerson      = "person"
	FieldDescription = "description"
)

// EntryTexts are the kind of an entry and the texts about it.
type EntryTexts struct {
	Kind, Title, Person, Description string
}

// EntryCorrections are what a user put in place of what was read; nil is no correction, an empty text one to nothing.
type EntryCorrections struct {
	Kind, Title, Person, Description *string
}

// Apply returns what is shown of an entry, the corrections or else what was read, and which fields are corrected, as
// [Entry.Corrected] has them.
func (c EntryCorrections) Apply(read EntryTexts) (EntryTexts, []string) {
	var fields []string

	for _, field := range []struct {
		name       string
		correction *string
	}{
		{FieldKind, c.Kind},
		{FieldTitle, c.Title},
		{FieldPerson, c.Person},
		{FieldDescription, c.Description},
	} {
		if field.correction != nil {
			fields = append(fields, field.name)
		}
	}

	return EntryTexts{
		Kind: corrected(c.Kind, read.Kind), Title: corrected(c.Title, read.Title),
		Person: corrected(c.Person, read.Person), Description: corrected(c.Description, read.Description),
	}, fields
}

// corrected returns the correction, or without one what was read.
func corrected(correction *string, read string) string {
	if correction != nil {
		return *correction
	}

	return read
}
