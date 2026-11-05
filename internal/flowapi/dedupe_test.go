package flowapi

import (
	"testing"
	"time"
)

// Item 9: clicking 施工 twice queued it twice. The same request again this
// soon, while the first is still going, is the first one; a different one,
// or the same later, is new.
func TestRepeatedClickIsOneRequest(t *testing.T) {
	s := newSent()
	still := func(string) bool { return true }
	t0 := time.Now()
	k := requestKey("p", "施工「登入」", []string{"b1"}, true, false)
	if id, wait := s.claim(k, t0, still); id != "" || wait {
		t.Fatal("the first click is new")
	}
	if _, wait := s.claim(k, t0.Add(100*time.Millisecond), still); !wait {
		t.Fatal("while the first is being made, a second click waits")
	}
	s.made(k, "r1", t0.Add(200*time.Millisecond))
	if id, _ := s.claim(k, t0.Add(time.Second), still); id != "r1" {
		t.Fatalf("a second click is the first request: %q", id)
	}
	if id, _ := s.claim(requestKey("p", "施工「登入」", []string{"b1"}, false, true), t0.Add(time.Second), still); id != "" {
		t.Fatal("加入佇列 is a different choice from 施工")
	}
	if id, _ := s.claim(k, t0.Add(sameRequestWindow+time.Second), still); id != "" {
		t.Fatal("the same request later is a new one")
	}
	k2 := requestKey("p", "別的", nil, false, false)
	s.claim(k2, t0, still)
	s.made(k2, "", t0) // it failed: trying again is new
	if id, wait := s.claim(k2, t0.Add(time.Second), still); id != "" || wait {
		t.Fatal("after a failure the request can be sent again")
	}
}

// One that ended (built, rejected) can be sent again at once.
func TestEndedRequestCanBeSentAgain(t *testing.T) {
	s := newSent()
	on := true
	still := func(string) bool { return on }
	t0 := time.Now()
	k := requestKey("p", "施工「介面」", []string{"ui"}, true, false)
	s.claim(k, t0, still)
	s.made(k, "r1", t0)
	if id, _ := s.claim(k, t0.Add(time.Second), still); id != "r1" {
		t.Fatal("still going: the same")
	}
	on = false
	if id, wait := s.claim(k, t0.Add(2*time.Second), still); id != "" || wait {
		t.Fatal("ended: a new one")
	}
}
