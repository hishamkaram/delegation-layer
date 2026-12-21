package pidvacancy

import "golang.org/x/sys/unix"

func probe(pid int) (bool, error) {
	// Darwin getpgid excludes zombies as well as reaped processes.
	return vacant(unix.Getpgid(pid))
}
