package scopefixture

// The probe supervisor client records the TMPDIR it was launched with, a
// control-allowlisted value the bound resolution never overrides.
const TMPDIRProbeScript = `#!/bin/sh
printf '%s' "${TMPDIR-unset}" > "$(dirname "$0")/tmpdir-seen"
case "${3-}" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  *) exit 64 ;;
esac
`
