package projectassets

import (
	"context"
	"os"
)

type MediaVariant struct {
	File       *os.File
	Descriptor DerivedFile
	Check      func(context.Context) error
}
