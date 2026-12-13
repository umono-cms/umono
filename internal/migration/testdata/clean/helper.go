package migration

// helper returns a value. No migration file of the package refers to it.
func helper() string {
	return "x"
}
