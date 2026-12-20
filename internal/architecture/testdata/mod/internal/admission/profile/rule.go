package profile

import (
	_ "example.test/fixture/internal/admission/preparation" // want "ownership/import profile imports its preparation coordinator"
	_ "example.test/fixture/internal/admission/preparationdata"
)
