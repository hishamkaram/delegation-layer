package observationdiag

import (
	"log"
)

func Report(report func(error), err error) {
	if report != nil {
		report(err)
		return
	}
	log.Printf("%v", err)
}
