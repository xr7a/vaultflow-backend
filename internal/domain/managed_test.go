package domain

import "testing"

func TestManagedPathGeneration(t *testing.T) {
	if got := ManagedProjectNoteID("Project-1"); got != "10_projects/vaultflow/project-1/project.md" {
		t.Fatalf("unexpected project path %q", got)
	}
	if got := ManagedTaskNoteID("Project-1", "Task-1"); got != "10_projects/vaultflow/project-1/tasks/task-1.md" {
		t.Fatalf("unexpected task path %q", got)
	}
	if got := ManagedInboxNoteID("idea"); got != "00_inbox/vaultflow/idea.md" {
		t.Fatalf("unexpected inbox path %q", got)
	}
}

func TestSlugifyTitle(t *testing.T) {
	if got := SlugifyTitle(" База данных / Idea "); got != "база_данных_idea" {
		t.Fatalf("unexpected slug %q", got)
	}
}

func TestObsidianPathForID(t *testing.T) {
	if got := ObsidianPathForID("00_inbox/vaultflow/idea.md"); got != "00_Inbox/vaultflow/idea.md" {
		t.Fatalf("unexpected obsidian inbox path %q", got)
	}
	if got := ObsidianPathForID("10_projects/vaultflow/p1/project.md"); got != "10_Projects/vaultflow/p1/project.md" {
		t.Fatalf("unexpected obsidian project path %q", got)
	}
}
