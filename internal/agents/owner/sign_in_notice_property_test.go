package owner

import (
	"math/rand"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// Over any mix of person messages, routine wakes, answers and model outages,
// the sign-in notice is posted exactly when a person's message waits and no
// notice was posted since a model was last available.
func TestPropertySignInNoticeOnlyForWaitingPeopleOncePerOutage(t *testing.T) {
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		store, project := setup(t)
		runner := Runner{Store: store}
		notices := func() int {
			channel, err := store.Main(project.ID)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, m := range channel.Messages {
				if m.Agent && m.Notice == board.MainSignInNotice {
					n++
				}
			}
			return n
		}
		waiting, noticed := false, false
		for step := 0; step < 14; step++ {
			switch r.Intn(6) {
			case 0:
				if _, err := store.PostMain(project.ID, "person", proptest.Word(r, 20), false); err != nil {
					t.Fatal(err)
				}
				waiting = true
			case 1:
				if _, err := store.WakeOwner(project.ID, board.OwnerWake{Kind: proptest.Pick(r, "onboard", "routine")}, "Wake "+proptest.Word(r, 8)); err != nil {
					t.Fatal(err)
				}
			case 2:
				if _, err := store.TakeMain(project.ID); err != nil {
					t.Fatal(err)
				}
				if _, err := store.PostMainReply(project.ID, board.MainReply{Text: "Answer " + proptest.Word(r, 8)}); err != nil {
					t.Fatal(err)
				}
				if err := store.SetMainWorking(project.ID, false); err != nil {
					t.Fatal(err)
				}
				waiting = false
			case 3:
				if err := store.SetMainModelAvailable(project.ID); err != nil {
					t.Fatal(err)
				}
				noticed = false
			default:
				before := notices()
				runner.noteNoModel(project.ID, nil)
				want := 0
				if waiting && !noticed {
					want = 1
				}
				if posted := notices() - before; posted != want {
					t.Fatalf("step %d: %d notices, want %d (person waiting %v, already noticed %v)", step, posted, want, waiting, noticed)
				}
				noticed = noticed || want == 1
			}
		}
	})
}
