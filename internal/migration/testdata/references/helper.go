package migration

// helper returns a value that a migration file refers to.
func helper() string {
	return "x"
}

// table is the name of the table of the pages.
const table = "pages"

// row is a row of the table of the pages.
type row struct {
	id int
}

// defaults are the default values of the table of the pages.
var defaults = []string{"a"}
