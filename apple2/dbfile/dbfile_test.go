package dbfile

import (
	"strings"
	"testing"
)

func TestDrive(t *testing.T) {
	if !strings.HasPrefix(uri(`D:\Foo #1\Photos.sqlite`, false), "file:///D:/Foo%20%231/Photos.sqlite?mode=ro&") {
		t.Fatal(uri(`D:\Foo #1\Photos.sqlite`, false))
	}
}
