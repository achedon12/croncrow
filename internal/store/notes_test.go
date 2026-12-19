package store

import (
	"testing"
	"time"
)

// TestNotes adds, edits and deletes the notes of a run, with their limit,
// and checks the run counts them and takes them along when it goes.
func TestNotes(t *testing.T) {
	s := newStore(t)
	_, job, _ := runbookJobs(t, s)
	run, err := s.RecordMissed(ctx, job, time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.CreateUser(ctx, "ops@example.com", "x", RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	uid := u.ID
	now := time.Unix(2000, 0)
	n, err := s.AddNote(ctx, NoteRun, run.ID, &uid, "ops@example.com", "Checked **the disk**", now)
	if err != nil || n.RunID == nil || *n.RunID != run.ID || n.JobID != job.ID || n.Author != "ops@example.com" || n.CreatedAt.Unix() != 2000 {
		t.Fatalf("note = %+v %v", n, err)
	}
	if target, id := n.Target(); target != NoteRun || id != run.ID {
		t.Fatalf("target = %s %d", target, id)
	}
	if r, err := s.RunByID(ctx, run.ID, false); err != nil || r.NoteCount != 1 {
		t.Fatalf("run = %+v %v", r, err)
	}
	if err := s.UpdateNote(ctx, n.ID, "Disk cleaned", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n, err = s.NoteByID(ctx, n.ID); err != nil || n.Body != "Disk cleaned" || n.UpdatedAt == nil || n.UpdatedAt.Unix() != 2060 {
		t.Fatalf("edited = %+v %v", n, err)
	}
	for i := 1; i < MaxNotesPerTarget; i++ {
		if _, err := s.AddNote(ctx, NoteRun, run.ID, nil, "x", "x", now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddNote(ctx, NoteRun, run.ID, nil, "x", "x", now); err != ErrTooManyNotes {
		t.Fatalf("over the limit: %v", err)
	}
	if err := s.DeleteNote(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNote(ctx, n.ID); err != ErrNotFound {
		t.Fatalf("deleted twice: %v", err)
	}
	if _, err := s.DB.Exec(`DELETE FROM runs WHERE id = ?`, run.ID); err != nil {
		t.Fatal(err)
	}
	if notes, err := s.Notes(ctx, NoteRun, run.ID); err != nil || len(notes) != 0 {
		t.Fatalf("notes of a deleted run = %d %v", len(notes), err)
	}
}
