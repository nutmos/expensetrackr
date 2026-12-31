package transaction

import (
	"fmt"

	"github.com/nutmos/expensetrackr/pkg/helper"
)

// Status is whether a transaction has happened.
type Status string

const (
	// Posted is a transaction that happened: its effect is in its balances.
	Posted Status = "posted"
	// Planned is a transaction that has not happened yet: it moves no
	// balance until it is posted.
	Planned Status = "planned"
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool { return s == Posted || s == Planned }

// ResolveStatus fills e.Status and e.AutoPost from in, a validated request, and
// prev, the stored transaction on PUT (nil on create). Call it before
// ConvertTransfer, which needs to know whether e is being posted.
func (e *Transaction) ResolveStatus(in CreateInput, prev *Transaction) {
	if e.Status == "" {
		e.Status = Posted
		if prev != nil {
			e.Status = prev.Status
		}
	}
	if e.Status != Planned {
		e.AutoPost = false
	} else if in.AutoPost != nil {
		e.AutoPost = *in.AutoPost
	} else {
		e.AutoPost = prev == nil || prev.Status != Planned || prev.AutoPost
	}
}

// checkStatus checks the optional status. An omitted one stays "" until
// ResolveStatus.
func (v *inputValidator) checkStatus() {
	if v.in.Status == nil {
		return
	}
	st := Status(helper.Normalize(*v.in.Status))
	switch {
	case st != "" && !st.Valid():
		v.fieldsErr.Add(FieldStatus, fmt.Sprintf("must be one of: %s, %s", Posted, Planned))
	case st == Planned && v.okType && !v.txn.Type.CanBePlanned():
		v.fieldsErr.Add(FieldStatus, "cannot be planned for "+withArticle(v.txn.Type))
	default:
		v.txn.Status = st
	}
}
