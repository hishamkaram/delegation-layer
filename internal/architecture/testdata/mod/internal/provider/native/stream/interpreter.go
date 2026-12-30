package stream

import (
	_ "example.test/fixture/internal/provider/native/display"        // want "ownership/import only code that shows a task to a person may read display output"
	_ "example.test/fixture/internal/provider/native/display/helper" // want "ownership/import only code that shows a task to a person may read display output"
	_ "example.test/fixture/internal/provider/native/stream/display" // want "ownership/import only code that shows a task to a person may read display output"
)
