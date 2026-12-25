package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"time"

	"github.com/thomas-vilte/dave-go/mediakeys"
	"github.com/thomas-vilte/mls-go"
	"github.com/thomas-vilte/mls-go/ciphersuite"
	"github.com/thomas-vilte/mls-go/credentials"
	"github.com/thomas-vilte/mls-go/extensions"
	"github.com/thomas-vilte/mls-go/framing"
	"github.com/thomas-vilte/mls-go/group"
	"github.com/thomas-vilte/mls-go/keypackages"
	"github.com/thomas-vilte/mls-go/storage/memory"
)

// circle is everybody who can hear a call. They are a group as in RFC 9420, and
// the voice server is only its messenger: it proposes whom to let in and whom
// to put out, a member answers with a commit that makes new keys, and the
// server chooses one of these commits for all. See
// https://github.com/discord/dave-protocol/blob/main/protocol.md.
//
// Each step is a tenth of a second and more of arithmetic for a Kindle, so a
// goroutine of its own does it. Speaking and listening go on meanwhile, with
// what is in the keyring.
type circle struct {
	keyring
	self  string        // this account
	id    []byte        // of the group: the channel
	yield time.Duration // in which somebody faster may make the commit
	tell  func(op int, data any) error
	fail  func(error)
	trace func(string)
	todo  chan func()

	// Only for the worker.
	present map[string]bool // users in the channel
	sender  []byte          // name and key of the server
	client  *mls.Client
	store   *memory.Store
	pack    []byte // with which others can let this account in
	lost    bool   // something could not be sent

	group    []byte // nil without one
	settled  bool   // the server knows it; else this account is on its own
	alone    bool   // and speaks with the keys of that
	number   uint64 // of the epoch
	seats    map[uint32]string
	proposed map[string]change // in this epoch, by reference
	own      *commit           // the server may choose it
	next     []transition      // announced, but not begun

	last     uint16 // transition that was heard of
	rescues  int
	commitAt time.Time
	rescueAt time.Time
}

// change is one proposal: a user to let in or a seat to empty.
type change struct {
	in   string
	out  bool
	seat uint32
}

type commit struct {
	body    []byte
	message []byte // with the welcome for those it lets in
	state   []byte // of the group afterwards
}

type transition struct {
	id    uint16
	epoch *epoch // nil if it ends the encryption
}

// notice has the fields of the messages that are not binary.
type notice struct {
	User       string   `json:"user_id"`
	Users      []string `json:"user_ids"`
	SSRC       uint32   `json:"ssrc"`
	AudioSSRC  uint32   `json:"audio_ssrc"`
	Transition uint16   `json:"transition_id"`
	Version    uint16   `json:"protocol_version"`
	Epoch      int      `json:"epoch"`
}

const (
	daveVersion = 1
	patience    = 15 * time.Second // with the server, when it has to act
	mostRescues = 2                // before joining the channel again
	yieldTime   = 800 * time.Millisecond

	mostProposal = 1 << 14 // bytes; a user to let in takes a few hundred

	suite = ciphersuite.MLS128DHKEMP256
)

var always = context.Background() // for a library that keeps everything in memory

func newCircle(self, channel string, tell func(int, any) error, fail func(error), trace func(string)) *circle {
	id, _ := strconv.ParseUint(channel, 10, 64)
	return &circle{self: self, id: binary.BigEndian.AppendUint64(nil, id), yield: yieldTime, tell: tell, fail: fail, trace: trace,
		todo: make(chan func(), 256), present: map[string]bool{self: true}, proposed: make(map[string]change)}
}

// do has the worker do something after all that came before.
func (c *circle) do(f func()) {
	select {
	case c.todo <- f:
	default:
		c.fail(ErrStale) // It is stuck.
	}
}

// run works until the call is over. It calls changed when the call became
// private, or is not any more.
func (c *circle) run(ctx context.Context, changed func()) {
	for {
		var wake <-chan time.Time
		if !c.waiting() {
			c.rescueAt = time.Time{}
		} else if c.rescueAt.IsZero() {
			c.rescueAt = time.Now().Add(patience)
		}
		at := c.commitAt
		if at.IsZero() || !c.rescueAt.IsZero() && c.rescueAt.Before(at) {
			at = c.rescueAt
		}
		if !at.IsZero() {
			wake = time.After(time.Until(at))
		}
		private, locked := c.state()
		select {
		case <-ctx.Done():
			return
		case f := <-c.todo:
			c.guard(f)
		case <-wake:
			c.guard(c.overdue)
		}
		if p, l := c.state(); p != private || l != locked {
			changed()
		}
	}
}

// waiting is true while the server has to act: let this account in with the
// others, choose a commit, or begin an epoch.
func (c *circle) waiting() bool {
	return c.pack != nil && (!c.settled && len(c.present) > 1 || c.own != nil && len(c.proposed) > 0 || len(c.next) > 0)
}

// guard keeps the app alive if what another member sent makes the library
// panic. This account then enters the group anew.
func (c *circle) guard(f func()) {
	defer func() {
		if p := recover(); p != nil {
			c.client, c.group = nil, nil
			c.flag(c.last, fmt.Errorf("panic: %v", p))
		}
	}()
	f()
}

// take handles a message of the server.
func (c *circle) take(op int, n notice, b []byte) {
	began := time.Now()
	switch op {
	case opClientsConnect:
		for _, u := range n.Users {
			c.present[u] = true
		}
		c.meet(len(c.present) > 1)
	case opClientDisconnect:
		if n.User != c.self {
			delete(c.present, n.User)
		}
		c.meet(len(c.present) > 1)
	case opPrepareTransition:
		c.prepare(n.Transition, n.Version)
	case opExecuteTransition:
		c.execute(n.Transition)
	case opPrepareEpoch:
		if n.Epoch == 1 && n.Version > 0 {
			c.start()
		}
	case opExternalSender:
		if !bytes.Equal(c.sender, b) && !c.settled {
			c.sender = bytes.Clone(b)
			c.drop()
		}
		c.create()
	case opProposals:
		c.consider(b)
	case opAnnounceCommit, opWelcome:
		if len(b) < 2 {
			return
		}
		if c.last = binary.BigEndian.Uint16(b); op == opWelcome {
			c.enter(c.last, b[2:])
		} else {
			c.follow(c.last, b[2:])
		}
	}
	c.trace("DAVE message " + strconv.Itoa(op) + ", " + strconv.Itoa(int(time.Since(began).Milliseconds())) + " ms")
}

// choose takes the version that the server picked for this call. 0 is for
// channels without this encryption, such as stages.
func (c *circle) choose(version uint16) {
	if version == 0 {
		c.bare()
		return
	}
	c.start()
}

// bare ends the group, and with it the encryption between the members.
func (c *circle) bare() {
	c.drop()
	c.pack = nil
	c.expose()
}

// start offers this account to a new group. The one before is over.
func (c *circle) start() {
	c.drop()
	c.next = nil
	c.rescueAt = time.Now().Add(patience)
	if c.client == nil {
		id, _ := strconv.ParseUint(c.self, 10, 64)
		c.store = memory.NewStore()
		client, err := mls.NewClient(binary.BigEndian.AppendUint64(nil, id), suite, mls.WithStorage(c.store, c.store),
			mls.WithCacheStrategy(mls.CacheNone), mls.WithLogger(slog.New(slog.DiscardHandler)))
		if err != nil {
			c.trouble("no identity", err)
			return
		}
		c.client = client
	}
	pack, err := c.client.FreshKeyPackageBytes(always, keypackages.InfiniteLifetime())
	if err != nil {
		c.trouble("no key package", err)
		return
	}
	c.pack = pack
	c.say(opKeyPackage, pack)
	c.create()
}

// create makes a group of one. The others can be let into it, or this account
// into one of theirs.
func (c *circle) create() {
	if c.group != nil || c.client == nil || c.pack == nil || c.sender == nil {
		return
	}
	id, err := c.client.CreateGroupWithExternalSender(always, c.id, c.pack, c.sender)
	if err != nil {
		c.trouble("no group", err)
		return
	}
	c.group, c.number, c.seats = id, 0, map[uint32]string{0: c.self}
}

// drop forgets the group. The library only does that for a member who leaves.
func (c *circle) drop() {
	if c.group != nil {
		if _, err := c.client.LeaveGroup(always, c.group); err != nil {
			c.client = nil // The next one knows of no group.
		}
	}
	c.group, c.settled, c.alone, c.own, c.commitAt = nil, false, false, nil, time.Time{}
	clear(c.proposed)
}

// consider takes a list of proposals, or of those that are taken back.
func (c *circle) consider(b []byte) {
	if c.group == nil || len(b) == 0 {
		return
	}
	list, _, ok := cut(b[1:])
	switch {
	case !ok:
		c.trouble("proposals cut off", nil)
		return
	case b[0] == 0:
		for _, m := range split(list) {
			if err := c.accept(m); err != nil {
				c.trouble("proposal", err)
			}
		}
	case b[0] == 1:
		var refs [][]byte
		for len(list) > 0 {
			ref, rest, ok := cut(list)
			if !ok {
				break
			}
			refs, list = append(refs, ref), rest
			delete(c.proposed, string(ref))
		}
		if err := c.client.RevokeProposals(always, c.group, refs); err != nil {
			c.trouble("proposal taken back", err)
		}
	}
	switch {
	case len(c.proposed) == 0:
		c.commitAt = time.Time{}
	case c.settled && c.nobodyElse():
		c.commit()
	case c.commitAt.IsZero():
		// All members may answer, but only the first answer counts. The
		// others compute it many times faster than a Kindle.
		c.commitAt = time.Now().Add(c.yield)
	}
}

// nobodyElse is true if no other member remains who could make the commit.
func (c *circle) nobodyElse() bool {
	empty := make(map[uint32]bool)
	for _, p := range c.proposed {
		if p.out {
			empty[p.seat] = true
		}
	}
	for seat, user := range c.seats {
		if user != c.self && !empty[seat] {
			return false
		}
	}
	return true
}

// accept checks a proposal. Only the server may make one, and only to put
// somebody out, or to let in who is in the channel.
func (c *circle) accept(b []byte) error {
	m, err := framing.UnmarshalMLSMessage(b)
	if err != nil {
		return err
	}
	public, ok := m.AsPublic()
	if !ok || public.Content.Sender.Type != framing.SenderTypeExternal {
		return errors.New("not by the server")
	}
	if public.Content.Epoch != c.number {
		return nil // For the group that this account is about to enter.
	}
	data, ok := public.Content.ProposalData()
	if !ok {
		return errors.New("not a proposal")
	}
	p, err := group.UnmarshalProposal(data)
	if err != nil {
		return err
	}
	var what change
	switch {
	case p.Type == group.ProposalTypeRemove && p.Remove != nil:
		what = change{out: true, seat: uint32(p.Remove.Removed)}
	case p.Type == group.ProposalTypeAdd && p.Add != nil && p.Add.KeyPackage != nil && p.Add.KeyPackage.LeafNode != nil:
		if what.in, err = userOf(p.Add.KeyPackage.LeafNode.Credential); err != nil {
			return err
		}
		if !c.present[what.in] {
			return errors.New("somebody who is not here")
		}
	default:
		return fmt.Errorf("of type %d", p.Type)
	}
	if err := c.client.ProcessPublicMessage(always, c.group, b); err != nil {
		return err
	}
	signed := framing.AuthenticatedContent{WireFormat: framing.WireFormatPublicMessage, Content: public.Content, Auth: public.Auth}
	c.proposed[string(group.ComputeProposalRef(signed.Marshal(), suite))] = what
	return nil
}

// commit answers all proposals of this epoch. The group stays as it is until
// the server has chosen, which may be somebody else's answer.
func (c *circle) commit() {
	c.commitAt = time.Time{}
	for _, p := range c.proposed {
		if p.out && c.seats[p.seat] == c.self {
			return // Nobody can put themselves out.
		}
	}
	c.rescueAt = time.Now().Add(patience)
	id := group.NewGroupID(c.group)
	before, err := c.store.LoadGroupState(always, id)
	if err != nil {
		c.trouble("commit", err)
		return
	}
	body, welcome, err := c.client.CommitPendingProposalsWithOptions(always, c.group,
		mls.CommitPendingProposalsOptions{GroupInfoOptions: []group.InfoOption{group.WithExternalPub(false)}})
	after, lost := c.store.LoadGroupState(always, id)
	if err := errors.Join(err, lost, c.store.SaveGroupState(always, id, before)); err != nil {
		c.trouble("commit", err)
		return
	}
	message := bytes.Clone(body)
	if len(welcome) > 0 {
		// The server wants to have it without its envelope.
		m, err := framing.UnmarshalMLSMessage(welcome)
		if err != nil {
			c.trouble("welcome", err)
			return
		}
		message = append(message, m.Welcome...)
	}
	c.own = &commit{body, message, after}
	c.say(opCommitWelcome, message)
}

// follow takes the commit that the server chose.
func (c *circle) follow(id uint16, b []byte) {
	var err error
	switch {
	case c.group == nil:
		return
	case c.own != nil && bytes.Equal(b, c.own.body):
		err = c.store.SaveGroupState(always, group.NewGroupID(c.group), c.own.state)
	case !c.settled:
		return // It is about the others. This account gets a welcome.
	default:
		if err = honest(b); err == nil {
			err = c.client.ProcessCommit(always, c.group, b)
		}
	}
	if err == nil {
		err = c.advance(id)
	}
	if err != nil {
		c.flag(id, err)
	}
}

// honest checks that a commit only refers to proposals, instead of bringing any
// that the server did not make.
func honest(b []byte) error {
	m, err := framing.UnmarshalMLSMessage(b)
	if err != nil {
		return err
	}
	public, ok := m.AsPublic()
	if !ok {
		return errors.New("a commit that cannot be read")
	}
	data, ok := public.Content.CommitData()
	if !ok {
		return errors.New("not a commit")
	}
	parsed, err := group.UnmarshalCommit(data)
	if err != nil {
		return err
	}
	for _, p := range parsed.Proposals {
		if p.Proposal != nil {
			return errors.New("a commit with a proposal of its own")
		}
	}
	return nil
}

// enter joins the group of the others.
func (c *circle) enter(id uint16, b []byte) {
	c.drop()
	w, err := group.UnmarshalWelcome(b)
	switch {
	case err != nil:
	case w.CipherSuite != suite:
		err = errors.New("unknown cipher suite")
	case c.client == nil:
		err = errors.New("no key package")
	default:
		c.group, err = c.client.JoinGroup(always, b)
	}
	if err == nil {
		err = c.advance(id)
	}
	if err != nil {
		c.flag(id, err)
	}
}

// advance prepares for the epoch that the group is in now. It begins as soon as
// everybody is ready for it, which the server finds out.
func (c *circle) advance(id uint16) error {
	e, err := c.derive()
	if err != nil {
		return err
	}
	c.settled, c.alone, c.own, c.commitAt = true, false, nil, time.Time{}
	clear(c.proposed)
	c.next = append(c.next, transition{id, e})
	if id == 0 {
		c.execute(id)
		return nil
	}
	c.rescueAt = time.Now().Add(patience)
	c.say(opTransitionReady, map[string]any{"transition_id": id})
	return nil
}

// derive computes the keys of everybody in the group.
func (c *circle) derive() (*epoch, error) {
	state, err := c.store.LoadGroupState(always, group.NewGroupID(c.group))
	if err != nil {
		return nil, err
	}
	g, err := group.UnmarshalGroupState(state)
	if err != nil {
		return nil, err
	}
	if err := c.genuine(g); err != nil {
		return nil, err
	}
	e, seats := &epoch{number: g.Epoch().AsUint64(), voices: make(map[string]*secret)}, make(map[uint32]string)
	for _, m := range g.GetMembers() {
		user, err := userOf(m.Credential)
		if err != nil {
			return nil, err
		}
		if e.voices[user] != nil {
			return nil, errors.New("somebody is in the group twice")
		}
		id, _ := strconv.ParseUint(user, 10, 64)
		base, err := mediakeys.DeriveSenderBaseSecret(g, id)
		if err != nil {
			return nil, err
		}
		ratchet, err := mediakeys.NewKeyRatchet(base)
		if err != nil {
			return nil, err
		}
		e.voices[user], seats[uint32(m.LeafIndex)] = &secret{ratchet: ratchet, count: mediakeys.NewNonceExpander()}, user
	}
	if e.voices[c.self] == nil {
		return nil, errors.New("not in the group")
	}
	c.number, c.seats = e.number, seats
	c.learn(e)
	return e, nil
}

// genuine checks that the server, and nobody else, can make proposals from
// outside of the group.
func (c *circle) genuine(g *group.Group) error {
	server, err := extensions.ParseSingleExternalSender(c.sender)
	if err != nil {
		return err
	}
	list := extensions.NewExternalSendersExtension()
	if err := list.AddSender(*server); err != nil {
		return err
	}
	want, err := list.ToExtension()
	if err != nil {
		return err
	}
	found := 0
	for _, e := range g.GroupContext().Extensions {
		if e.Type == want.Type {
			if found++; !bytes.Equal(e.Data, want.Data) {
				return errors.New("somebody else can propose changes")
			}
		}
	}
	if found != 1 {
		return errors.New("the server cannot propose changes")
	}
	return nil
}

// userOf reads the name that a member goes by.
func userOf(c *credentials.Credential) (string, error) {
	if c == nil || len(c.Identity) != 8 {
		return "", errors.New("a member without a name")
	}
	return strconv.FormatUint(binary.BigEndian.Uint64(c.Identity), 10), nil
}

// prepare is for a change that no commit belongs to.
func (c *circle) prepare(id, version uint16) {
	switch {
	case version == 0 && id == 0:
		c.bare()
	case version == 0:
		c.relax()
		c.next = append(c.next, transition{id, nil})
		c.say(opTransitionReady, map[string]any{"transition_id": id})
	case id == 0 && !c.settled && !c.alone:
		// Nobody else is here.
		c.create()
		if c.group == nil {
			return
		}
		e, err := c.derive()
		if err != nil {
			c.flag(id, err)
			return
		}
		c.alone, c.next = true, []transition{{id, e}}
		c.execute(id)
	}
}

// execute begins what was announced under this number.
func (c *circle) execute(id uint16) {
	for i, t := range c.next {
		if t.id != id {
			continue
		}
		if c.next, c.rescues = c.next[i+1:], 0; t.epoch == nil {
			c.bare()
		} else {
			c.begin(t.epoch, c.self)
		}
		return
	}
}

func (c *circle) overdue() {
	now := time.Now()
	if !c.commitAt.IsZero() && !now.Before(c.commitAt) {
		c.commit()
	}
	if !c.rescueAt.IsZero() && !now.Before(c.rescueAt) {
		c.flag(c.last, errors.New("no answer"))
	}
}

// flag says that a message did not fit. The server then puts this account out
// of the group and lets it in again, which bothers everybody, so there is an
// end to it.
func (c *circle) flag(id uint16, err error) {
	c.trouble("not in the group", err)
	c.hush()
	if c.rescues++; c.rescues > mostRescues {
		c.drop()
		c.pack = nil
		c.fail(ErrStale)
		return
	}
	c.say(opInvalidCommit, map[string]any{"transition_id": id})
	c.start()
}

func (c *circle) say(op int, data any) {
	if c.tell(op, data) != nil {
		c.lost = true
	}
}

// repeat says again what the last connection to the server may have swallowed.
func (c *circle) repeat() {
	if !c.lost {
		return
	}
	c.lost = false
	if !c.settled && c.pack != nil {
		c.say(opKeyPackage, c.pack)
	}
	if c.own != nil {
		c.say(opCommitWelcome, c.own.message)
	}
	for _, t := range c.next {
		c.say(opTransitionReady, map[string]any{"transition_id": t.id})
	}
}

var numbers = regexp.MustCompile(`[0-9a-fA-F]{6,}`)

// trouble traces an error without the numbers in it, which may stand for a
// user, a channel or a key.
func (c *circle) trouble(what string, err error) {
	text := "DAVE: " + what
	if err != nil {
		text += ": " + numbers.ReplaceAllString(err.Error(), "…")
	}
	c.trace(text)
}

// cut takes the first of the vectors that MLS writes with their length ahead.
func cut(b []byte) (first, rest []byte, ok bool) {
	if len(b) == 0 || b[0]>>6 == 3 {
		return nil, nil, false
	}
	size := 1 << (b[0] >> 6) // of the length: 1, 2 or 4 bytes
	if len(b) < size {
		return nil, nil, false
	}
	n := int(b[0] & 0x3f)
	for _, v := range b[1:size] {
		n = n<<8 | int(v)
	}
	if len(b)-size < n {
		return nil, nil, false
	}
	return b[size : size+n], b[size+n:], true
}

// split separates the messages of a list. Their length is nowhere to be read,
// and the library takes exactly one, so each end is found by trying.
func split(b []byte) (messages [][]byte) {
	next := []byte{0, 1, 0, 1} // how a message of MLS 1.0 begins
	whole := func(b []byte) bool {
		_, err := framing.UnmarshalMLSMessage(b)
		return err == nil
	}
	for len(b) > 0 {
		end := len(b) // Most lists have only one.
		if !whole(b) {
			for i := len(next); i < min(len(b), mostProposal); i++ {
				if bytes.HasPrefix(b[i:], next) && whole(b[:i]) {
					end = i
					break
				}
			}
		}
		messages, b = append(messages, b[:end]), b[end:]
	}
	return messages
}
