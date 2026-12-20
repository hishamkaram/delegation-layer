package faultfixture

// BaseFaultInjector is a no-op implementation of FaultInjector.
type BaseFaultInjector struct{}

func (b *BaseFaultInjector) OnStageWrite(_ string, data []byte) (int, error) {
	return len(data), nil
}

func (b *BaseFaultInjector) OnStageBarrier(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnStageClose(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnLink(_, _ string) error {
	return nil
}

func (b *BaseFaultInjector) OnPostLinkDirBarrier(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnCleanupUnlink(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnCleanupDirBarrier(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnDirBarrier(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnParentDirBarrier(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnRawWrite(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnRawBarrier(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnRawClose(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnRawDirBarrier(_ string) error {
	return nil
}

func (b *BaseFaultInjector) OnAfterLinkDirBarrier(_ string) error { return nil }
