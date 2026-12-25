package audio

import "time"

// pacer decides how many packets go to the headset. It sends one for each
// that comes in, because both directions run on the clock of the radio. That
// alone would leave the earphones with a gap for every packet that is lost on
// the way here, so the pacer also watches the time.
type pacer struct {
	packet time.Duration // of sound in one packet
	begun  time.Time
	sent   time.Duration // of sound, since then
}

const (
	behind    = 15 * time.Millisecond // of real time before packets are made up
	mostBurst = 45 * time.Millisecond // more would only be thrown away
)

// due takes the number of packets that just came in. Made up of the result
// are those that must have been lost.
func (p *pacer) due(now time.Time, got int) (send, made int) {
	if p.begun.IsZero() {
		p.begun = now
	}
	p.sent += time.Duration(got) * p.packet
	late := now.Sub(p.begun) - p.sent
	if late >= behind {
		made = int(late / p.packet)
		p.sent += time.Duration(made) * p.packet
		late -= time.Duration(made) * p.packet
	}
	// Two clocks never agree. Follow the radio, but only slowly.
	p.begun = p.begun.Add(late / 1024)
	if most := int(mostBurst / p.packet); got+made > most {
		return most, made
	}
	return got + made, made
}
