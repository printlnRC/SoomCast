// Tests for quick-command list management.
package main

import (
	"reflect"
	"testing"
)

func TestNormalizeQuickCommands(t *testing.T) {
	got := normalizeQuickCommands([]string{" uptime -p ", "", "df -h", "uptime -p"})
	want := []string{"uptime -p", "df -h"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeQuickCommands() = %#v, want %#v", got, want)
	}
}

func TestAppendQuickCommand(t *testing.T) {
	commands := []string{"uptime -p"}

	got, added := appendQuickCommand(commands, "  df -h ")
	if !added || !reflect.DeepEqual(got, []string{"uptime -p", "df -h"}) {
		t.Fatalf("appendQuickCommand() = (%#v, %t), want new command appended", got, added)
	}

	got, added = appendQuickCommand(got, " df -h ")
	if added || !reflect.DeepEqual(got, []string{"uptime -p", "df -h"}) {
		t.Fatalf("appendQuickCommand() duplicate = (%#v, %t), want unchanged list", got, added)
	}

	got, added = appendQuickCommand(got, " ")
	if added || !reflect.DeepEqual(got, []string{"uptime -p", "df -h"}) {
		t.Fatalf("appendQuickCommand() empty = (%#v, %t), want unchanged list", got, added)
	}
}

func TestRemoveQuickCommand(t *testing.T) {
	commands := []string{"uptime -p", "df -h", "docker ps"}

	got, removed := removeQuickCommand(commands, 1)
	if !removed || !reflect.DeepEqual(got, []string{"uptime -p", "docker ps"}) {
		t.Fatalf("removeQuickCommand() = (%#v, %t), want middle item removed", got, removed)
	}

	got, removed = removeQuickCommand(got, -1)
	if removed || !reflect.DeepEqual(got, []string{"uptime -p", "docker ps"}) {
		t.Fatalf("removeQuickCommand() invalid index = (%#v, %t), want unchanged list", got, removed)
	}
}
