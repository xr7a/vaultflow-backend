package vault

import "testing"

func TestExtractLinks(t *testing.T) {
	body := "Do [[Task One]] and [[Projects/Task Two|second task]]. Docs: [spec](https://example.com/spec)."

	links := ExtractLinks(body)
	if len(links) != 3 {
		t.Fatalf("expected 3 links, got %d", len(links))
	}

	if links[0].Kind != "wikilink" || links[0].Target != "Task One" || links[0].Display != "Task One" {
		t.Fatalf("unexpected first link: %#v", links[0])
	}
	if links[1].Target != "Projects/Task Two" || links[1].Display != "second task" {
		t.Fatalf("unexpected second link: %#v", links[1])
	}
	if !links[2].External || links[2].Kind != "markdown" {
		t.Fatalf("unexpected third link: %#v", links[2])
	}
}
