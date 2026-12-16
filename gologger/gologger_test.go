package gologger

import "testing"

func TestNewLoggerKeepsGlobal(t *testing.T) {
	t.Chdir(t.TempDir()) // New creates ./logs

	global := New(SetServiceName("app"))
	if Logger != global {
		t.Fatal("New must set the global Logger")
	}

	other := NewLogger(SetServiceName("GoRedis"))
	if other == global || Logger != global {
		t.Fatal("NewLogger must not replace the global Logger")
	}
}

func TestSharedLogFile(t *testing.T) {
	a := sharedLogFile("logs/test.log")
	b := sharedLogFile("logs/test.log")
	c := sharedLogFile("logs/other.log")
	if a != b {
		t.Fatal("same file name must share one writer")
	}
	if a == c {
		t.Fatal("different file names must not share a writer")
	}
}
