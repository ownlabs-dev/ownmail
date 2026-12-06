package davobj

import (
	"testing"
	"time"
)

func TestInstances(t *testing.T) {
	t.Parallel()
	data := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\n" +
		"BEGIN:VEVENT\r\nUID:s\r\nDTSTAMP:20260101T000000Z\r\nDTSTART;TZID=Europe/Berlin:20260302T090000\r\nDTEND;TZID=Europe/Berlin:20260302T100000\r\n" +
		"RRULE:FREQ=WEEKLY;COUNT=4\r\nEXDATE;TZID=Europe/Berlin:20260309T090000\r\nSUMMARY:Weekly\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:s\r\nDTSTAMP:20260101T000000Z\r\nRECURRENCE-ID;TZID=Europe/Berlin:20260316T090000\r\nDTSTART;TZID=Europe/Berlin:20260316T110000\r\nDTEND;TZID=Europe/Berlin:20260316T120000\r\nSUMMARY:Moved\r\nEND:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	_, cal, err := ParseCalendar([]byte(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	budget := 100
	list, ok := Instances(cal, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), &budget)
	if !ok {
		t.Fatal("budget")
	}
	var got []string
	for _, in := range list {
		got = append(got, in.Start.Format("01-02T15:04")+" "+in.RecurrenceID+" "+in.Comp.Props.Get("SUMMARY").Value)
	}
	want := []string{"03-02T08:00 20260302T080000Z Weekly", "03-23T08:00 20260323T080000Z Weekly", "03-16T10:00 20260316T080000Z Moved"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	allDay := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:d\r\nDTSTAMP:20260101T000000Z\r\nDTSTART;VALUE=DATE:20260305\r\nSUMMARY:Day\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	_, cal, _ = ParseCalendar([]byte(allDay), nil)
	list, _ = Instances(cal, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), &budget)
	if len(list) != 1 || !list[0].AllDay || list[0].End.Sub(list[0].Start) != 24*time.Hour {
		t.Fatalf("all day %+v", list)
	}
}
