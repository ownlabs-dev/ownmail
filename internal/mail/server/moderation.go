package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/lang"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/smtpd"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Moderated groups (#154): mail from senders a group does not take waits
// for its moderators (smtpd, storage.Hold). Moderators are told by a short
// mail in their inbox, at most once an hour per group, and decide in their
// own area (account: /account/api/moderation).

// tellEvery is how often a moderator is told about one group at most.
const tellEvery = time.Hour

var moderationTexts = lang.Catalog{
	"subject": {
		lang.English: "Mail to {group} waits for you",
		lang.German:  "Mail an {group} wartet auf dich",
	},
	"text": {
		lang.English: `A message to {group} waits for you to let it through: from {from}, "{subject}".

Only certain senders may write to {group}. As one of its moderators, you decide whether this one reaches it. The sender is not told either way.

Let it through or discard it at https://{host}/#account-moderation

A message nobody decides on is removed after 7 days. You get this note at most once an hour for {group}.
`,
		lang.German: `Eine Nachricht an {group} wartet darauf, dass du sie durchlässt: von {from}, „{subject}“.

An {group} dürfen nur bestimmte Absender schreiben. Als Moderator entscheidest du, ob diese Nachricht ankommt. Der Absender erfährt davon nichts.

Lass sie durch oder verwirf sie unter https://{host}/#account-moderation

Eine Nachricht, über die niemand entscheidet, wird nach 7 Tagen entfernt. Diesen Hinweis bekommst du für {group} höchstens einmal pro Stunde.
`,
	},
}

// tellModerators puts a note into the inbox of every moderator of the
// held message's group, unless they were told about the group within the
// last hour.
func (s *Server) tellModerators(h storage.Held) {
	dir := s.Directory()
	g, ok := dir.Group(h.Group)
	host := dir.Hostname()
	if !ok || host == "" {
		return
	}
	now := time.Now()
	ctx := context.Background()
	for _, m := range dir.Moderators(g) {
		key := m.StorageID + " " + h.Group
		s.toldMu.Lock()
		if s.told == nil {
			s.told = map[string]time.Time{}
		}
		last, was := s.told[key]
		if !was || now.Sub(last) >= tellEvery {
			s.told[key] = now
		}
		s.toldMu.Unlock()
		if was && now.Sub(last) < tellEvery {
			continue
		}
		language, _ := s.store.Language(ctx, m.StorageID)
		t := lang.Of(language)
		from, subject := h.From, h.Subject
		if from == "" {
			from = h.Sender
		}
		msg, err := buildMessage(host, "no-reply@"+host, m.Address, &config.OutgoingMail{
			FromName: nearlyFullFromName,
			Subject:  moderationTexts.Text(t, "subject", "group", h.Group),
			Text:     moderationTexts.Text(t, "text", "group", h.Group, "from", from, "subject", subject, "host", host),
		}, now)
		if err == nil {
			_, err = s.store.Append(ctx, m.StorageID, storage.Inbox, strings.NewReader(string(msg)), storage.AppendOptions{})
		}
		if err != nil && !errors.Is(err, storage.ErrOverQuota) {
			s.log.Error("mail: tell moderator", "mailbox", m.Address, "err", err)
		}
	}
}

// ReleaseHeld lets a held message through to its group.
func (s *Server) ReleaseHeld(ctx context.Context, id string) error {
	return smtpd.ReleaseHeld(ctx, s.smtpOptions(), id)
}

// sweepHeld removes, once an hour, messages that waited too long, and
// those of groups that are gone or no longer moderated.
func (s *Server) sweepHeld(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		dir := s.Directory()
		keep := func(group string) bool {
			g, ok := dir.Group(group)
			return ok && len(dir.Moderators(g)) > 0
		}
		if n, err := s.store.SweepHeld(ctx, keep); err != nil {
			if ctx.Err() == nil {
				s.log.Error("mail: sweep held messages", "err", err)
			}
		} else if n > 0 {
			s.log.Info("mail: messages that waited for moderators removed", "messages", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// SyncGroupShares gives the members of groups that calendars and address
// books are shared with their shares (#155), as the groups are now.
func (s *Server) SyncGroupShares(ctx context.Context) error {
	dir := s.Directory()
	members := func(owner, group string) []string {
		g, ok := dir.Group(group)
		if !ok {
			return nil
		}
		_, gd, _ := config.SplitAddress(g.Address)
		og, _ := dir.Organisation(gd)
		oo, _ := dir.OrganisationOf(owner)
		if og == "" || og != oo {
			return nil
		}
		var out []string
		for _, m := range dir.GroupMembers(group) {
			if dir.MayShareCollection(owner, m.StorageID) {
				out = append(out, m.StorageID)
			}
		}
		return out
	}
	n, err := s.store.SyncGroupShares(ctx, members)
	if n > 0 {
		s.log.Info("mail: shares with groups follow their members", "changed", n)
	}
	return err
}
