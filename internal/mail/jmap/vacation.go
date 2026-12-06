package jmap

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/client"
)

// The VacationResponse is the mailbox's out-of-office reply (the simple
// settings of the mailbox area). Its dates are whole days: fromDate is the
// first day, toDate the day after the last (both in UTC).

const vacationID = "singleton"

func (c *call) vacationClient() *client.Client {
	return client.New(c.h.o.Backend, c.s.g, client.Options{Now: c.h.o.Now})
}

func vacationState(o client.OutOfOffice) string {
	b, _ := json.Marshal(o)
	return hashState(string(b))
}

func vacationObject(o client.OutOfOffice) map[string]any {
	date := func(d string, next bool) any {
		if d == "" {
			return nil
		}
		t, err := time.Parse("2006-01-02", d)
		if err != nil {
			return nil
		}
		if o.Zone != "" {
			if z, err := time.Parse("-0700", o.Zone); err == nil {
				t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, z.Location())
			}
		}
		if next {
			t = t.AddDate(0, 0, 1)
		}
		return t.UTC().Format(time.RFC3339)
	}
	return map[string]any{"id": vacationID, "isEnabled": o.Enabled, "fromDate": date(o.Start, false),
		"toDate": date(o.End, true), "subject": nilIfEmpty(o.Subject), "textBody": nilIfEmpty(o.Text), "htmlBody": nil}
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func vacationGet(c *call, raw json.RawMessage) (any, error) {
	var args getArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	o, err := c.vacationClient().OutOfOfficeOf(c.ctx, a.box.Address)
	if errors.Is(err, client.ErrNotManage) || errors.Is(err, client.ErrNotFound) {
		return nil, &methodError{Type: "forbidden", Description: "you may not see this mailbox's out-of-office reply"}
	} else if err != nil {
		return nil, err
	}
	list, notFound := []any{}, []string{}
	if args.IDs == nil || containsStr(*args.IDs, vacationID) {
		list = append(list, props(vacationObject(o), args.Properties))
	}
	if args.IDs != nil {
		for _, id := range *args.IDs {
			if id != vacationID {
				notFound = append(notFound, id)
			}
		}
	}
	return map[string]any{"accountId": a.id(), "state": vacationState(o), "list": list, "notFound": notFound}, nil
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func vacationSet(c *call, raw json.RawMessage) (any, error) {
	var args setArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	cl := c.vacationClient()
	cur, err := cl.OutOfOfficeOf(c.ctx, a.box.Address)
	if errors.Is(err, client.ErrNotManage) || errors.Is(err, client.ErrNotFound) {
		return nil, &methodError{Type: "forbidden", Description: "you may not change this mailbox's out-of-office reply"}
	} else if err != nil {
		return nil, err
	}
	old := vacationState(cur)
	if args.IfInState != nil && *args.IfInState != old {
		return nil, &methodError{Type: "stateMismatch"}
	}
	res := newSetResponse(a.id(), old)
	res.NewState = old
	for cid := range args.Create {
		res.NotCreated[cid] = &setError{Type: "singleton"}
	}
	for _, id := range args.Destroy {
		res.NotDestroyed[id] = &setError{Type: "singleton"}
	}
	for id, patch := range args.Update {
		if id != vacationID {
			res.NotUpdated[id] = notFound()
			continue
		}
		next := cur
		if cur.HandWritten {
			res.NotUpdated[id] = forbidden("this mailbox's filters were written in a mail program; change the reply there")
			continue
		}
		var bad *setError
		for k, v := range patch {
			switch k {
			case "isEnabled":
				if json.Unmarshal(v, &next.Enabled) != nil {
					bad = invalidProps("isEnabled is true or false", k)
				}
			case "subject":
				var s *string
				json.Unmarshal(v, &s)
				next.Subject = ""
				if s != nil {
					next.Subject = *s
				}
			case "textBody":
				var s *string
				json.Unmarshal(v, &s)
				next.Text = ""
				if s != nil {
					next.Text = *s
				}
			case "htmlBody":
				var s *string
				json.Unmarshal(v, &s)
				if s != nil && *s != "" {
					if next.Text == "" {
						next.Text = client.HTMLText(*s)
					}
				}
			case "fromDate", "toDate":
				var s *string
				if json.Unmarshal(v, &s) != nil {
					bad = invalidProps("dates are in RFC 3339 form", k)
					break
				}
				d := ""
				if s != nil {
					t, err := time.Parse(time.RFC3339, *s)
					if err != nil {
						bad = invalidProps("dates are in RFC 3339 form", k)
						break
					}
					t = t.UTC()
					if k == "toDate" {
						// the last day is the day before
						t = t.Add(-time.Second)
					}
					d = t.Format("2006-01-02")
				}
				next.Zone = "+0000"
				if k == "fromDate" {
					next.Start = d
				} else {
					next.End = d
				}
			case "id":
			default:
				bad = invalidProps("this property cannot be set", k)
			}
		}
		if bad != nil {
			res.NotUpdated[id] = bad
			continue
		}
		if next.Zone == "" {
			next.Zone = cur.Zone
		}
		o, err := cl.SetOutOfOffice(c.ctx, a.box.Address, next)
		var ie *client.InvalidError
		switch {
		case errors.As(err, &ie):
			res.NotUpdated[id] = invalidProps(ie.Msg)
			continue
		case errors.Is(err, client.ErrHandWritten):
			res.NotUpdated[id] = forbidden(err.Error())
			continue
		case err != nil:
			return nil, err
		}
		res.Updated[id] = nil
		res.NewState = vacationState(o)
	}
	return res, nil
}
