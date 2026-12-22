package ui

import "testing"

func TestPreferenceSurfaces(t *testing.T) {
	a := testApp(t)
	a.offline = true
	for _, screen := range []string{"settings", "connection", "lists", "notify", "chat", "place", "zones"} {
		a.move(screen)
		renderFixture(t, a, "preferences-"+screen)
		if len(a.buttons) == 0 {
			t.Fatal("missing preferences screen")
		}
		for i, b := range a.buttons {
			for _, prev := range a.buttons[:i] {
				if b.r.Overlaps(prev.r) {
					t.Fatal("overlapping preferences controls on " + screen)
				}
			}
		}
	}
}

func TestPreferenceNavigation(t *testing.T) {
	a := testApp(t)
	a.offline = true
	a.move("guilds")
	a.options()
	tap := func(x, y int, want string) {
		t.Helper()
		a.Render()
		a.Tap(x, y)
		if a.screen != want || a.busy != "" || a.live.stream != nil {
			t.Fatal("unexpected preferences transition to " + a.screen)
		}
	}
	tap(400, 310, "connection")
	tap(962, 325, "connection")
	tap(962, 490, "connection")
	if !a.db.NoLive || !a.db.UnlockOffline {
		t.Fatal("connection switches did not change preferences")
	}
	for i, want := range []int{300, 0, 3000} {
		tap(200+334*i, 847, "connection")
		if a.db.BatchMS != want {
			t.Fatal("incorrect live grouping delay")
		}
	}
	for i, want := range []int{0, 1, 5, 15, 30} {
		tap(135+200*i, 1173, "connection")
		if a.db.Minutes != want {
			t.Fatal("incorrect fallback sync interval")
		}
	}
	tap(400, 325, "connection")
	tap(400, 490, "connection")
	if a.db.NoLive || a.db.UnlockOffline {
		t.Fatal("could not enable live updates or connect on unlock")
	}
	tap(64, 75, "settings")
	tap(400, 495, "notify")
	tap(64, 75, "settings")
	tap(400, 610, "chat")
	for y, set := range map[int]*bool{250: &a.db.NoTyping, 400: &a.db.QuietTyping, 560: &a.db.PingReplies, 765: &a.db.HideIcons} {
		tap(962, y, "chat")
		if !*set {
			t.Fatal("chat switch at ", y, " did not change")
		}
		tap(962, y, "chat")
		if *set {
			t.Fatal("chat switch at ", y, " did not change back")
		}
	}
	tap(64, 75, "settings")
	tap(400, 800, "place")
	tap(400, 1010, "zones")
	tap(64, 75, "place")
	tap(64, 75, "settings")
	tap(400, 920, "save")
	tap(989, 84, "settings")
	a.Clean()
	tap(400, 1150, "settings")
	if !a.Clean() {
		t.Fatal("manual screen refresh did not request a clean")
	}
	tap(400, 1270, "remove")
	tap(64, 75, "settings")
	tap(64, 75, "guilds")
}

func TestListPreferencesKeepSeparateCursors(t *testing.T) {
	a := testApp(t)
	a.offline = true
	a.move("guilds")
	a.server = dmHome // The previous visit can still refer to a DM.
	a.index, a.selectedServerPage = 4, 4
	a.options()
	a.Render()
	a.Tap(400, 410)
	if a.screen != "lists" {
		t.Fatal("missing lists route")
	}
	a.Render()
	a.Tap(800, 737)
	a.Tap(969, 1013)
	if a.index != 4 || !a.db.AlphaDMs || !a.db.HidePreviews {
		t.Fatal("DM preference changed the guild cursor or failed to persist")
	}
	a.Tap(800, 410)
	if a.index != 0 || a.selectedServerPage != 0 || !a.db.AlphaGuilds {
		t.Fatal("guild sort did not reset both server cursors")
	}
	a.returnTo, a.index = "channels", 5
	a.Render()
	a.Tap(265, 410)
	if a.db.AlphaGuilds || a.index != 5 {
		t.Fatal("guild sort should not reset the DM cursor")
	}
	a.Tap(265, 737)
	if a.db.AlphaDMs || a.index != 0 {
		t.Fatal("DM sort did not return to the first page")
	}
}
