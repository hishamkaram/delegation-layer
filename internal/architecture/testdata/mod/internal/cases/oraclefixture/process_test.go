package oraclefixture

import (
	"os"
)

var discardHandle = (*os.Process).Release // want "ownership/orphan (*os.Process).Release outside the deliberate orphan launcher"
