package transfer

import "testing"

func TestExclusiveDestination(t *testing.T) {
	dir := t.TempDir()
	first, err := AcquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := AcquireLock(dir); err == nil {
		second.Release()
		t.Error("two simultaneous writers")
	}
	first.Release()
	next, err := AcquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	next.Release()
}
