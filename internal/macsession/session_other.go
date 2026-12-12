//go:build !darwin

package macsession

const supported = false

func current() Observation { return Observation{} }
