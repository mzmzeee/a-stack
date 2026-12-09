package stack

import (
	"context"
	"database/sql"
	"strings"
)

func taskRevision(expected int64, t Task) error {
	err := expectedRevision(expected, t.Revision)
	if e, ok := err.(*Error); ok && e.Code == "conflict" {
		e.CurrentProgress = t.Progress
	}

	return err
}

// taskChangeFields refuses a request field that the action does not take.
func taskChangeFields(allowed string, r TaskChangeRequest) error {
	for key, present := range map[string]bool{"title": r.Title != nil, "description": r.Description != nil, "ticket_ref": r.TicketRef != nil, "agent_id": r.AgentID != "", "progress": r.Progress != "", "reason": r.Reason != "", "summary": r.Summary != "", "report": r.Report != nil, "question": r.Question != "", "note": r.Note != "", "location": r.Location != "", "reference_revision": r.ReferenceRevision != "", "reference_id": r.ReferenceID != ""} {
		if present && !strings.Contains(" "+allowed+" ", " "+key+" ") {
			return failure("invalid_input", "field does not apply to this Task action")
		}
	}

	return nil
}

func (s *Store) ChangeTask(ctx context.Context, token, action string, r TaskChangeRequest) (Receipt, error) {
	a, ok := taskActions[action]
	if !ok {
		return Receipt{}, failure("invalid_input", "unknown Task action")
	}

	if err := taskChangeFields(a.fields, r); err != nil {
		return Receipt{}, err
	}

	return s.Mutate(ctx, token, operation(r.OperationID, "task."+action, r.SessionID, r), replayTask(a.who == whoAssignee), func(ctx context.Context, tx *sql.Tx, p Principal) (Receipt, error) {
		session, err := OpenSession(ctx, tx, p, r.Context)
		if err != nil {
			return Receipt{}, err
		}

		task, err := taskInSession(ctx, tx, r.TaskID, r.SessionID)
		if err != nil {
			return Receipt{}, err
		}

		switch {
		case a.who == whoAssignee:
			err = RequireTaskAssignee(ctx, tx, p, task)
		case a.who == whoOrchestratorOrOperator && p.Kind == OperatorCapability:
		case a.who == whoOrchestrator || a.who == whoOrchestratorOrOperator:
			err = RequireOrchestrator(p, session)
		default:
			err = failure("forbidden", "Task action names no caller")
		}

		if err != nil {
			return Receipt{}, err
		}

		if action == "attention.set" {
			question, err := openQuestion(ctx, tx, task.ID)
			if err != nil {
				return Receipt{}, err
			}

			if question != nil {
				return Receipt{}, &Error{Code: "conflict", Message: "Task already has an open Operator question", CurrentRevision: &task.Revision, CurrentProgress: task.Progress, CurrentQuestion: question}
			}
		}

		if err = taskRevision(r.ExpectedRevision, task); err != nil {
			return Receipt{}, err
		}

		e := &taskEdit{ctx: ctx, tx: tx, p: p, r: r, task: task}
		if err = a.run(e); err != nil {
			return Receipt{}, err
		}

		task = e.task
		nullable := func(ref string) any {
			if ref == "" {
				return nil
			}

			return ref
		}
		// updated_by names an Agent. An Operator archive keeps the last Agent; the
		// history entry records the Operator.
		updatedBy := p.SubjectID
		if p.Kind == OperatorCapability {
			updatedBy = task.UpdatedBy
		}

		_, err = tx.ExecContext(ctx, "UPDATE tasks SET title=?,ticket_ref=?,description_ref=?,report_ref=?,reason_ref=?,result_ref=?,progress=?,revision=revision+1,updated_by=?,updated_at=?,report_at=?,archived_at=?,ended_at=? WHERE id=?", task.Title, task.TicketRef, nullable(task.descriptionRef), nullable(task.reportRef), nullable(task.reasonRef), nullable(task.resultRef), task.Progress, updatedBy, now(), task.ReportAt, task.ArchivedAt, task.EndedAt, task.ID)
		if err != nil {
			return Receipt{}, err
		}

		if err = recordTask(ctx, tx, p, task.ID, "task."+action, task.Revision+1, e.change); err != nil {
			return Receipt{}, err
		}

		if err = bumpSessionRead(ctx, tx, r.SessionID); err != nil {
			return Receipt{}, err
		}

		return Receipt{ResourceID: task.ID, Revision: task.Revision + 1, Outcome: action}, nil
	})
}

// taskEdit is one Task change while its action runs. The action changes task
// and change; ChangeTask then writes the Task row and the history entry.
type taskEdit struct {
	ctx    context.Context
	tx     *sql.Tx
	p      Principal
	r      TaskChangeRequest
	task   Task
	change TaskChange
}

// taskCaller is who may run a Task action. The zero value names no caller,
// so a table row without one refuses every caller.
type taskCaller int

const (
	whoOrchestrator taskCaller = iota + 1
	whoAssignee
	whoOrchestratorOrOperator
)

// taskActions lists each Task change action: the request fields it takes, who
// may run it and its function.
var taskActions = map[string]struct {
	fields string
	who    taskCaller
	run    func(*taskEdit) error
}{
	"edit":              {"title description ticket_ref", whoOrchestrator, (*taskEdit).edit},
	"assign":            {"agent_id", whoOrchestrator, (*taskEdit).assign},
	"unassign":          {"agent_id", whoOrchestrator, (*taskEdit).unassign},
	"status":            {"progress reason summary", whoAssignee, (*taskEdit).status},
	"reopen":            {"reason", whoAssignee, (*taskEdit).reopen},
	"archive":           {"", whoOrchestratorOrOperator, (*taskEdit).archive},
	"unarchive":         {"", whoOrchestratorOrOperator, (*taskEdit).unarchive},
	"report":            {"report", whoAssignee, (*taskEdit).report},
	"attention.set":     {"question", whoAssignee, (*taskEdit).ask},
	"attention.resolve": {"note", whoAssignee, (*taskEdit).resolve},
	"reference.add":     {"location reference_revision", whoAssignee, (*taskEdit).addReference},
	"reference.remove":  {"reference_id", whoAssignee, (*taskEdit).removeReference},
}

// setText stores body as a new text version of kind, unless it equals the
// current text, and points current at it.
func (e *taskEdit) setText(kind, body string, current *string, max int, required bool) error {
	field := kind
	if kind == "result" {
		field = "summary"
	}

	if err := validText(field, body, max, required); err != nil {
		return err
	}

	old, stored := defaultText(kind, e.task.Progress)
	if *current != "" {
		var err error
		if old, err = contentBody(e.ctx, e.tx, *current); err != nil {
			return err
		}

		stored = true
	}

	if stored && old == body {
		return nil
	}

	id, err := insertContent(e.ctx, e.tx, e.p, e.task.ID, kind, body)
	if err != nil {
		return err
	}

	*current = id
	e.change.TextIDs = append(e.change.TextIDs, id)

	return nil
}

func (e *taskEdit) edit() error {
	r := e.r
	if r.Title == nil && r.Description == nil && r.TicketRef == nil {
		return failure("invalid_input", "at least one definition field required")
	}

	if r.Title != nil {
		if err := validText("title", *r.Title, 256, true); err != nil {
			return err
		}

		if *r.Title != e.task.Title && len(e.task.Claims) > 0 {
			if err := bumpWorkspaceClaims(e.ctx, e.tx, r.WorkspaceID); err != nil {
				return err
			}
		}

		e.task.Title = *r.Title
		e.change.Title = r.Title
	}

	if r.Description != nil {
		if err := e.setText("description", *r.Description, &e.task.descriptionRef, MaxTaskTextBytes, false); err != nil {
			return err
		}
	}

	if r.TicketRef != nil {
		if err := checkTicket(e.ctx, e.tx, r.SessionID, e.task.ID, *r.TicketRef); err != nil {
			return err
		}

		e.task.TicketRef = *r.TicketRef
		e.change.TicketRef = r.TicketRef
	}

	return nil
}

// assigned checks the Agent of an assign or unassign and reports whether it
// is a current assignee of the Task.
func (e *taskEdit) assigned() (bool, error) {
	if _, err := agentInSession(e.ctx, e.tx, e.r.AgentID, e.r.SessionID); err != nil {
		return false, err
	}

	var exists int
	err := e.tx.QueryRowContext(e.ctx, "SELECT count(*) FROM task_assignees WHERE task_id=? AND agent_id=?", e.task.ID, e.r.AgentID).Scan(&exists)

	return exists != 0, err
}

func (e *taskEdit) assign() error {
	assigned, err := e.assigned()
	if err != nil {
		return err
	}

	if assigned {
		return failure("conflict", "Task assignment already has the requested state")
	}

	if err = addAssignee(e.ctx, e.tx, e.p, e.r.SessionID, e.task.ID, e.r.AgentID, now()); err != nil {
		return err
	}

	return e.assignmentChanged()
}

func (e *taskEdit) unassign() error {
	assigned, err := e.assigned()
	if err != nil {
		return err
	}

	if !assigned {
		return failure("conflict", "Task assignment already has the requested state")
	}

	if _, err = e.tx.ExecContext(e.ctx, "DELETE FROM task_assignees WHERE task_id=? AND agent_id=?", e.task.ID, e.r.AgentID); err != nil {
		return err
	}

	if err = suppressTaskMentions(e.ctx, e.tx, e.task.ID, e.r.AgentID); err != nil {
		return err
	}

	return e.assignmentChanged()
}

// assignmentChanged records the Agent and, when the Task holds claims, moves
// the Workspace claim revision on: the claim warnings name the assignees.
func (e *taskEdit) assignmentChanged() error {
	e.change.AgentID = e.r.AgentID
	if len(e.task.Claims) > 0 {
		return bumpWorkspaceClaims(e.ctx, e.tx, e.r.WorkspaceID)
	}

	return nil
}

func (e *taskEdit) status() error {
	r, task := e.r, &e.task
	if task.done() {
		return failure("conflict", "reopen the Task before another progress update")
	}

	// The new progress picks the default text that setText compares with.
	task.Progress = r.Progress
	var err error
	switch r.Progress {
	case "waiting":
		if r.Summary != "" {
			return failure("invalid_input", "summary applies only to whole-Task completion")
		}

		err = e.setText("reason", r.Reason, &task.reasonRef, MaxTaskNoteBytes, true)
	case "working":
		if r.Summary != "" {
			return failure("invalid_input", "summary applies only to whole-Task completion")
		}

		err = e.setText("reason", r.Reason, &task.reasonRef, MaxTaskNoteBytes, false)
	case "finished":
		if r.Reason != "" {
			return failure("invalid_input", "completion uses a result summary")
		}

		err = e.setText("result", r.Summary, &task.resultRef, MaxTaskNoteBytes, true)
		task.reasonRef = ""
	case "cancelled":
		if r.Summary != "" {
			return failure("invalid_input", "cancellation uses a reason")
		}

		err = e.setText("reason", r.Reason, &task.reasonRef, MaxTaskNoteBytes, true)
	default:
		return failure("invalid_input", "unknown Task progress")
	}

	if err != nil {
		return err
	}

	e.change.Progress = r.Progress
	if task.done() {
		task.EndedAt = now()

		result, removeErr := e.tx.ExecContext(e.ctx, "DELETE FROM task_claims WHERE task_id=?", task.ID)
		if removeErr != nil {
			return removeErr
		}

		if count, countErr := result.RowsAffected(); countErr != nil {
			return countErr
		} else if count > 0 {
			if err := bumpWorkspaceClaims(e.ctx, e.tx, r.WorkspaceID); err != nil {
				return err
			}
		}
	}

	return nil
}

func (e *taskEdit) reopen() error {
	task := &e.task
	if !task.done() {
		return failure("conflict", "only Finished or Cancelled Tasks can be reopened")
	}

	if err := e.setText("reason", e.r.Reason, &task.reasonRef, MaxTaskNoteBytes, true); err != nil {
		return err
	}

	task.Progress = "waiting"
	e.change.Progress = "waiting"
	task.ArchivedAt, task.EndedAt = "", ""

	return nil
}

func (e *taskEdit) archive() error {
	if !e.task.done() {
		return failure("conflict", "only Finished or Cancelled Tasks can be archived")
	}

	if e.task.ArchivedAt != "" {
		return failure("conflict", "Task is already archived")
	}

	e.task.ArchivedAt = now()
	return nil
}

func (e *taskEdit) unarchive() error {
	if e.task.ArchivedAt == "" {
		return failure("conflict", "Task was not archived with task archive")
	}

	e.task.ArchivedAt = ""
	return nil
}

func (e *taskEdit) report() error {
	if e.r.Report == nil {
		return failure("invalid_input", "report required")
	}

	if err := e.setText("report", *e.r.Report, &e.task.reportRef, MaxTaskTextBytes, false); err != nil {
		return err
	}

	e.task.ReportAt = now()
	return nil
}

func (e *taskEdit) ask() error {
	if err := validText("question", e.r.Question, MaxTaskNoteBytes, true); err != nil {
		return err
	}

	id := opaqueID()
	if _, err := e.tx.ExecContext(e.ctx, "INSERT INTO task_questions(id,task_id,question,asker_id,asked_at) VALUES(?,?,?,?,?)", id, e.task.ID, e.r.Question, e.p.SubjectID, now()); err != nil {
		return err
	}

	e.change.QuestionID = id

	return nil
}

func (e *taskEdit) resolve() error {
	if err := validText("note", e.r.Note, MaxTaskNoteBytes, true); err != nil {
		return err
	}

	question, err := openQuestion(e.ctx, e.tx, e.task.ID)
	if err != nil {
		return err
	}

	if question == nil {
		return failure("conflict", "Task has no open Operator question")
	}

	if _, err = e.tx.ExecContext(e.ctx, "UPDATE task_questions SET note=?,resolver_id=?,resolved_at=? WHERE id=?", e.r.Note, e.p.SubjectID, now(), question.ID); err != nil {
		return err
	}

	e.change.QuestionID = question.ID

	return nil
}

func (e *taskEdit) addReference() error {
	r := e.r
	if err := validText("location", r.Location, 2048, true); err != nil {
		return err
	}

	if err := validText("reference_revision", r.ReferenceRevision, 128, false); err != nil {
		return err
	}

	lower := strings.ToLower(strings.TrimSpace(r.Location))
	for _, prefix := range []string{"javascript:", "data:", "vbscript:"} {
		if strings.HasPrefix(lower, prefix) {
			return failure("invalid_input", "executable reference URLs are forbidden")
		}
	}

	var exists int
	if err := e.tx.QueryRowContext(e.ctx, "SELECT count(*) FROM task_references WHERE task_id=? AND location=? AND revision=? AND removed_at IS NULL", e.task.ID, r.Location, r.ReferenceRevision).Scan(&exists); err != nil {
		return err
	}

	if exists != 0 {
		return failure("conflict", "reference already exists")
	}

	id := opaqueID()
	if _, err := e.tx.ExecContext(e.ctx, "INSERT INTO task_references(id,task_id,location,revision,added_by,added_at) VALUES(?,?,?,?,?,?)", id, e.task.ID, r.Location, r.ReferenceRevision, e.p.SubjectID, now()); err != nil {
		return err
	}

	e.change.ReferenceID = id

	return nil
}

func (e *taskEdit) removeReference() error {
	if !validToken(e.r.ReferenceID) {
		return failure("invalid_input", "Reference ID required")
	}

	result, err := e.tx.ExecContext(e.ctx, "UPDATE task_references SET removed_by=?,removed_at=? WHERE id=? AND task_id=? AND removed_at IS NULL", e.p.SubjectID, now(), e.r.ReferenceID, e.task.ID)
	if err != nil {
		return err
	}

	n, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if n != 1 {
		return failure("not_found", "active reference not found in Task")
	}

	e.change.ReferenceID = e.r.ReferenceID

	return nil
}
