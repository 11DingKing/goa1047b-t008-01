package service

import (
	"testing"
	"time"

	"github.com/arctic-express/scheduler/internal/domain"
	"github.com/arctic-express/scheduler/internal/store"
)

// waitlistFixture builds two same-route windows: win-1 whose slot is full and
// has a waitlist, and win-2 on the next voyage with spare capacity.
type waitlistFixture struct {
	store  *store.Store
	rec    *RecoveryService
	notify *mockNotifier
}

func newWaitlistFixture(t *testing.T, nextCapacity int) *waitlistFixture {
	t.Helper()
	s := store.New()
	cutoff := time.Now().Add(48 * time.Hour)
	s.SaveWindow(&domain.PeakWindow{
		ID: "win-1", VoyageID: "voy-1", OriginPort: "CNYTN", DestinationPort: "NLRTM",
		CutoffTime: cutoff, StartTime: cutoff.Add(-48 * time.Hour), EndTime: cutoff.Add(24 * time.Hour),
		Capacity: 1, OversellRatio: 0.1,
	})
	s.SaveWindow(&domain.PeakWindow{
		ID: "win-2", VoyageID: "voy-2", OriginPort: "CNYTN", DestinationPort: "NLRTM",
		CutoffTime: cutoff.Add(72 * time.Hour), StartTime: cutoff.Add(24 * time.Hour),
		EndTime: cutoff.Add(96 * time.Hour), Capacity: nextCapacity, OversellRatio: 0.1,
	})
	s.SaveSlot(&domain.Slot{
		ID: "slot-1", WindowID: "win-1", VoyageID: "voy-1", Capacity: 1,
		Booked: 1, Status: domain.SlotStatusLocked,
	})
	s.SaveSlot(&domain.Slot{
		ID: "slot-2", WindowID: "win-2", VoyageID: "voy-2", Capacity: nextCapacity,
		Status: domain.SlotStatusAvailable,
	})
	notify := &mockNotifier{}
	return &waitlistFixture{store: s, rec: NewRecoveryService(s, notify), notify: notify}
}

// enqueue registers a container plus a queued reservation and appends it to the
// window waitlist, mirroring what a rejected lock request leaves behind.
func (f *waitlistFixture) enqueue(t *testing.T, id, destPort string) {
	t.Helper()
	containerID := "c-" + id
	registerContainer(f.store, containerID, "owner-"+id, domain.CargoTypeNormal, destPort)
	r := &domain.Reservation{
		ID: id, SlotID: "slot-1", WindowID: "win-1", ContainerID: containerID,
		OwnerID: "owner-" + id, CargoType: domain.CargoTypeNormal,
		Status: domain.ReservationQueued, CreatedAt: time.Now().UTC(),
	}
	f.store.SaveReservation(r)
	pos := f.store.AddToWaitlist("win-1", id)
	r.QueuePosition = pos
	f.store.SaveReservation(r)
}

// TestRescheduleFromWaitlist_MovesEveryQueuedReservation covers the batch
// reschedule of a whole waitlist onto the next voyage when that voyage has
// enough capacity for everyone: no queued reservation may be left behind and
// none may be counted twice.
func TestRescheduleFromWaitlist_MovesEveryQueuedReservation(t *testing.T) {
	f := newWaitlistFixture(t, 5)
	queued := []string{"req-a", "req-b", "req-c"}
	for _, id := range queued {
		f.enqueue(t, id, "NLRTM")
	}

	result, err := f.rec.RescheduleFromWaitlist("win-1", "slot-2", time.Now().UTC())
	if err != nil {
		t.Fatalf("reschedule from waitlist: %v", err)
	}

	seen := map[string]int{}
	for _, id := range result.Rescheduled {
		seen[id]++
	}
	for _, id := range queued {
		if seen[id] != 1 {
			t.Fatalf("reservation %s rescheduled %d time(s), want exactly 1; rescheduled=%v",
				id, seen[id], result.Rescheduled)
		}
	}
	if len(result.Rescheduled) != len(queued) {
		t.Fatalf("rescheduled %d reservations, want %d: %v",
			len(result.Rescheduled), len(queued), result.Rescheduled)
	}
	if len(result.Failed) != 0 {
		t.Fatalf("failed = %v, want none while the next voyage still has capacity", result.Failed)
	}

	for _, id := range queued {
		r, ok := f.store.GetReservation(id)
		if !ok {
			t.Fatalf("reservation %s disappeared", id)
		}
		if r.Status != domain.ReservationRescheduled {
			t.Fatalf("reservation %s status = %s, want %s", id, r.Status, domain.ReservationRescheduled)
		}
		if r.SlotID != "slot-2" || r.WindowID != "win-2" {
			t.Fatalf("reservation %s moved to slot=%s window=%s, want slot-2/win-2", id, r.SlotID, r.WindowID)
		}
		if r.ManualFlag {
			t.Fatalf("reservation %s was flagged for manual handling despite available capacity", id)
		}
	}

	if wl := f.store.GetWaitlist("win-1"); len(wl) != 0 {
		t.Fatalf("waitlist still holds %v, want empty after every entry was rescheduled", wl)
	}
	slot2, _ := f.store.GetSlot("slot-2")
	if slot2.Booked != len(queued) {
		t.Fatalf("next voyage booked = %d, want %d", slot2.Booked, len(queued))
	}
}

// TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued covers a
// waitlist that mixes destination ports: only cargo bound for the original
// destination is moved, and the rest stays queued in its original order.
func TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued(t *testing.T) {
	f := newWaitlistFixture(t, 5)
	f.enqueue(t, "req-rtm-1", "NLRTM")
	f.enqueue(t, "req-ham", "DEHAM")
	f.enqueue(t, "req-rtm-2", "NLRTM")
	f.enqueue(t, "req-rtm-3", "NLRTM")

	result, err := f.rec.RescheduleFromWaitlist("win-1", "slot-2", time.Now().UTC())
	if err != nil {
		t.Fatalf("reschedule from waitlist: %v", err)
	}

	want := map[string]bool{"req-rtm-1": true, "req-rtm-2": true, "req-rtm-3": true}
	if len(result.Rescheduled) != len(want) {
		t.Fatalf("rescheduled = %v, want the three NLRTM reservations", result.Rescheduled)
	}
	for _, id := range result.Rescheduled {
		if !want[id] {
			t.Fatalf("rescheduled unexpected reservation %s: %v", id, result.Rescheduled)
		}
	}

	hamburg, _ := f.store.GetReservation("req-ham")
	if hamburg.Status != domain.ReservationQueued {
		t.Fatalf("DEHAM reservation status = %s, want %s", hamburg.Status, domain.ReservationQueued)
	}
	if wl := f.store.GetWaitlist("win-1"); len(wl) != 1 || wl[0] != "req-ham" {
		t.Fatalf("waitlist = %v, want only [req-ham]", wl)
	}
}

// TestRescheduleFromWaitlist_FlagsOverflowForManualHandling covers a next
// voyage that cannot take the whole waitlist: the entries that fit are moved
// and the overflow is flagged for manual handling instead of being dropped.
func TestRescheduleFromWaitlist_FlagsOverflowForManualHandling(t *testing.T) {
	f := newWaitlistFixture(t, 2)
	queued := []string{"req-a", "req-b", "req-c", "req-d"}
	for _, id := range queued {
		f.enqueue(t, id, "NLRTM")
	}

	result, err := f.rec.RescheduleFromWaitlist("win-1", "slot-2", time.Now().UTC())
	if err != nil {
		t.Fatalf("reschedule from waitlist: %v", err)
	}

	// slot-2 has capacity 2 and a 10% oversell ratio that is not confirmed,
	// so exactly two reservations fit and the remaining two must be flagged.
	if len(result.Rescheduled) != 2 {
		t.Fatalf("rescheduled = %v, want exactly 2", result.Rescheduled)
	}
	if len(result.Failed) != 2 {
		t.Fatalf("failed = %v, want exactly 2", result.Failed)
	}

	// Every queued reservation must be accounted for exactly once, either as
	// rescheduled or as failed; none may be reported twice or silently dropped.
	seen := map[string]int{}
	for _, id := range result.Rescheduled {
		seen[id]++
	}
	for _, id := range result.Failed {
		seen[id]++
	}
	for _, id := range queued {
		if seen[id] != 1 {
			t.Fatalf("reservation %s reported %d time(s), want exactly 1; rescheduled=%v failed=%v",
				id, seen[id], result.Rescheduled, result.Failed)
		}
	}

	for _, id := range result.Failed {
		r, _ := f.store.GetReservation(id)
		if !r.ManualFlag {
			t.Fatalf("overflow reservation %s was not flagged for manual handling", id)
		}
	}
	slot2, _ := f.store.GetSlot("slot-2")
	if slot2.Booked != 2 {
		t.Fatalf("next voyage booked = %d, want 2", slot2.Booked)
	}
}
