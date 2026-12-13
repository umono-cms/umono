package migration

import (
	_ "gorm.io/gorm"
	_ "os"
)

// helper returns a value. This file is not a migration file, so the imports
// that it makes are no error.
func helper() string {
	return "x"
}
