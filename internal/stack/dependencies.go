package stack

import (
	"context"
	"database/sql"
	"errors"
)

type Dependency struct {
	ID                   string `json:"id"`
	PrerequisiteID       string `json:"prerequisite_id"`
	DependentID          string `json:"dependent_id"`
	PrerequisiteProgress string `json:"prerequisite_progress"`
	DependentProgress    string `json:"dependent_progress"`
	CreatedBy            string `json:"created_by"`
	CreatedAt            string `json:"created_at"`
}
type DependencyRequest struct {
	Context
	OperationID           string `json:"operation_id"`
	ExpectedGraphRevision int64  `json:"expected_graph_revision"`
	PrerequisiteID        string `json:"prerequisite_id"`
	DependentID           string `json:"dependent_id"`
}

// cycleCheckSQL counts the new prerequisite among the Tasks reachable from the
// new dependent. CROSS JOIN fixes the join order without relying on table
// statistics: each recursive step searches dependencies_from for the edges
// out of one reached Task, instead of scanning every edge of the Session.
const cycleCheckSQL = `WITH RECURSIVE reachable(id) AS (SELECT ? UNION SELECT d.dependent_id FROM reachable p CROSS JOIN dependencies d WHERE d.session_id=? AND d.prerequisite_id=p.id) SELECT count(*) FROM reachable WHERE id=?`

func (s *Store) ChangeDependency(ctx context.Context, token, action string, r DependencyRequest) (Receipt, error) {
	if action != "add" && action != "remove" {
		return Receipt{}, failure("invalid_input", "unknown dependency action")
	}

	return s.Mutate(ctx, token, operation(r.OperationID, "dependency."+action, r.SessionID, r), func(ctx context.Context, tx *sql.Tx, p Principal, receipt Receipt) error {
		_, err := ReadSession(ctx, tx, p, r.Context)
		return err
	}, func(ctx context.Context, tx *sql.Tx, p Principal) (Receipt, error) {
		session, err := OpenSession(ctx, tx, p, r.Context)
		if err != nil {
			return Receipt{}, err
		}

		if err = RequireOrchestrator(p, session); err != nil {
			return Receipt{}, err
		}

		if err = expectedRevision(r.ExpectedGraphRevision, session.GraphRevision); err != nil {
			return Receipt{}, err
		}

		if _, err = taskInSession(ctx, tx, r.PrerequisiteID, r.SessionID); err != nil {
			return Receipt{}, err
		}

		if _, err = taskInSession(ctx, tx, r.DependentID, r.SessionID); err != nil {
			return Receipt{}, err
		}

		if r.PrerequisiteID == r.DependentID {
			return Receipt{}, failure("invalid_input", "dependency cannot point to itself")
		}

		var id string

		err = tx.QueryRowContext(ctx, "SELECT id FROM dependencies WHERE session_id=? AND prerequisite_id=? AND dependent_id=?", r.SessionID, r.PrerequisiteID, r.DependentID).Scan(&id)
		found := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Receipt{}, err
		}

		if action == "add" {
			if found {
				return Receipt{}, failure("conflict", "dependency already exists")
			}

			var cycle int
			if err = tx.QueryRowContext(ctx, cycleCheckSQL, r.DependentID, r.SessionID, r.PrerequisiteID).Scan(&cycle); err != nil {
				return Receipt{}, err
			}

			if cycle != 0 {
				return Receipt{}, failure("conflict", "dependency would create a cycle")
			}

			id = opaqueID()
		} else if !found {
			return Receipt{}, failure("not_found", "dependency not found")
		}

		if err = writeEdge(ctx, tx, p, r.SessionID, action, id, r.PrerequisiteID, r.DependentID, session.GraphRevision+1, now()); err != nil {
			return Receipt{}, err
		}

		if err = bumpGraph(ctx, tx, r.SessionID); err != nil {
			return Receipt{}, err
		}

		return Receipt{ResourceID: id, Revision: session.GraphRevision + 1, Outcome: action}, nil
	})
}

// writeEdge adds or removes one dependency edge and records the change in
// graph_history at the given graph revision and time.
func writeEdge(ctx context.Context, tx *sql.Tx, p Principal, session, action, id, prerequisite, dependent string, revision int64, timestamp string) error {
	var err error
	switch action {
	case "add":
		_, err = tx.ExecContext(ctx, "INSERT INTO dependencies(id,session_id,prerequisite_id,dependent_id,created_by,created_at) VALUES(?,?,?,?,?,?)", id, session, prerequisite, dependent, p.SubjectID, timestamp)
	case "remove":
		_, err = tx.ExecContext(ctx, "DELETE FROM dependencies WHERE id=?", id)
	default:
		return failure("invalid_input", "unknown dependency action")
	}

	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, "INSERT INTO graph_history(session_id,actor_id,action,edge_id,prerequisite_id,dependent_id,revision,received_at) VALUES(?,?,?,?,?,?,?,?)", session, p.SubjectID, action, id, prerequisite, dependent, revision, timestamp)

	return err
}
