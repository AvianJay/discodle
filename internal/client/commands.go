package client

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// Kinds of application command, and of the options of a slash command.
// https://docs.discord.food/interactions/application-commands
const (
	SlashCommand   = 1
	MemberCommand  = 2
	MessageCommand = 3

	optSub, optGroup = 1, 2

	OptString  = 3
	OptInteger = 4
	OptBool    = 5
	OptUser    = 6
	OptChannel = 7
	OptRole    = 8
	OptMention = 9
	OptNumber  = 10
	OptFile    = 11
)

// Command is one thing an app offers in a channel. A command with
// subcommands becomes one Command for each, with Path naming the way there.
type Command struct {
	ID, App, AppName, Version string
	Name                      string // as it is sent
	Title                     string // as it is shown, in the account's language
	About                     string
	Kind                      int
	Path                      []step
	Options                   []Param
}
type step struct {
	Type int
	Name string
}

// Param is what Discord calls an option of a command.
type Param struct {
	Type          int
	Name, Title   string
	About         string
	Required      bool
	Complete      bool // the app suggests values while one types
	Choices       []Choice
	ChannelTypes  []int
	Min, Max      *float64
	Short, Length int // characters; Length 0 is no limit
}
type Choice struct {
	Title string
	Value json.RawMessage
}

// The parts of the index that decide what is offered here.
type wireReach struct {
	Channels map[string]bool `json:"channels"`
}
type wireOption struct {
	Type         int          `json:"type"`
	Name         string       `json:"name"`
	Default      string       `json:"name_default"`
	Local        string       `json:"name_localized"`
	About        string       `json:"description"`
	LocalAbout   string       `json:"description_localized"`
	Required     bool         `json:"required"`
	Complete     bool         `json:"autocomplete"`
	Options      []wireOption `json:"options"`
	ChannelTypes []int        `json:"channel_types"`
	Min          *float64     `json:"min_value"`
	Max          *float64     `json:"max_value"`
	Short        int          `json:"min_length"`
	Length       int          `json:"max_length"`
	Choices      []wireChoice `json:"choices"`
}
type wireChoice struct {
	Name  string          `json:"name"`
	Local string          `json:"name_localized"`
	Value json.RawMessage `json:"value"`
}

func choicesOf(list []wireChoice) []Choice {
	var out []Choice
	for _, c := range list[:min(len(list), 25)] {
		out = append(out, Choice{first(c.Local, c.Name), c.Value})
	}
	return out
}

type wireIndex struct {
	Apps []struct {
		ID    string     `json:"id"`
		Name  string     `json:"name"`
		Reach *wireReach `json:"permissions"`
	} `json:"applications"`
	Commands []struct {
		wireOption
		ID       string     `json:"id"`
		App      string     `json:"application_id"`
		Version  string     `json:"version"`
		NSFW     bool       `json:"nsfw"`
		Contexts []int      `json:"contexts"`
		Reach    *wireReach `json:"permissions"`
	} `json:"application_commands"`
}

func first(names ...string) string {
	for _, s := range names {
		if s != "" {
			return s
		}
	}
	return ""
}

// maxCommands bounds the list kept in memory, subcommands included.
const maxCommands = 2000

// Commands lists what apps offer in one channel. It is asked for once, when
// the reader starts a command there.
func (c *Client) Commands(guild, channel string) ([]Command, error) {
	if !valid(channel) || guild != "dm" && !valid(guild) {
		return nil, ErrInvalid
	}
	path := "/guilds/" + guild + "/application-command-index"
	if guild == "dm" {
		path = "/channels/" + channel + "/application-command-index"
	}
	var index wireIndex
	if err := c.request("GET", path, nil, &index, true); err != nil {
		return nil, err
	}
	return index.list(guild == "dm", channel), nil
}

func (index *wireIndex) list(private bool, channel string) []Command {
	apps := map[string]string{}
	closed := map[string]bool{}
	for _, app := range index.Apps {
		apps[app.ID] = app.Name
		if app.Reach != nil {
			if open, set := app.Reach.Channels[channel]; set && !open {
				closed[app.ID] = true
			}
		}
	}
	var out []Command
	for _, w := range index.Commands {
		kind := w.Type
		if kind == 0 {
			kind = SlashCommand
		}
		shut := closed[w.App]
		if w.Reach != nil {
			if open, set := w.Reach.Channels[channel]; set {
				shut = !open
			}
		}
		if shut || w.NSFW || kind > MessageCommand || !valid(w.ID) || !valid(w.App) || !valid(w.Version) || !inContext(w.Contexts, private) {
			continue
		}
		cmd := Command{ID: w.ID, App: w.App, AppName: apps[w.App], Version: w.Version, Kind: kind,
			Name: first(w.Default, w.Name), Title: first(w.Local, w.Name), About: first(w.LocalAbout, w.About)}
		if kind == SlashCommand {
			cmd.Title = "/" + cmd.Title
		}
		out = expand(out, cmd, w.Options, 0)
	}
	return out
}

// Contexts are 0 for a server, 1 for the app's own DM and 2 for other DMs.
func inContext(list []int, private bool) bool {
	if len(list) == 0 {
		return true
	}
	for _, v := range list {
		if private == (v != 0) {
			return true
		}
	}
	return false
}

func expand(out []Command, cmd Command, options []wireOption, depth int) []Command {
	if len(options) > 0 && options[0].Type <= optGroup && depth < 2 {
		for _, o := range options {
			if o.Type != optSub && o.Type != optGroup {
				continue
			}
			next := cmd
			next.Path = append(append([]step(nil), cmd.Path...), step{o.Type, first(o.Default, o.Name)})
			next.Title += " " + first(o.Local, o.Name)
			next.About = first(o.LocalAbout, o.About, cmd.About)
			if o.Type == optGroup {
				out = expand(out, next, o.Options, depth+1)
			} else {
				out = expand(out, next, o.Options, 2)
			}
		}
		return out
	}
	if len(out) >= maxCommands || len(options) > 25 {
		return out
	}
	for _, o := range options {
		p := Param{Type: o.Type, Name: first(o.Default, o.Name), Title: first(o.Local, o.Name), About: first(o.LocalAbout, o.About),
			Required: o.Required, Complete: o.Complete, ChannelTypes: o.ChannelTypes, Min: o.Min, Max: o.Max, Short: o.Short, Length: o.Length,
			Choices: choicesOf(o.Choices)}
		cmd.Options = append(cmd.Options, p)
	}
	return append(out, cmd)
}

// Supported is false for a command this reader cannot fill in.
func (cmd Command) Supported() bool {
	for _, o := range cmd.Options {
		if o.Required && (o.Type < OptString || o.Type >= OptFile) {
			return false
		}
	}
	return true
}

// Encode turns what was typed into the value that is sent, or reports false
// if the option does not allow it. The choice of a listed value skips this.
func (o Param) Encode(text string) (json.RawMessage, bool) {
	inRange := func(v float64) bool {
		return math.Abs(v) <= 1<<53 && (o.Min == nil || v >= *o.Min) && (o.Max == nil || v <= *o.Max)
	}
	var value any
	switch o.Type {
	case OptString:
		n := len(utf16.Encode([]rune(text)))
		if !utf8.ValidString(text) || n < o.Short || n > 6000 || o.Length > 0 && n > o.Length {
			return nil, false
		}
		value = text
	case OptInteger:
		v, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
		if err != nil || !inRange(float64(v)) {
			return nil, false
		}
		value = v
	case OptNumber:
		v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil || math.IsNaN(v) || !inRange(v) {
			return nil, false
		}
		value = v
	case OptBool:
		value = text == "true"
	case OptUser, OptChannel, OptRole, OptMention:
		if !valid(text) {
			return nil, false
		}
		value = text
	default:
		return nil, false
	}
	b, err := json.Marshal(value)
	return b, err == nil
}

// Nonce marks a request so that its answers on the Gateway can be told from
// others. Discord's own form is a time-based ID.
func Nonce() string {
	return strconv.FormatInt((time.Now().UnixMilli()-1420070400000)<<22, 10)
}

// Invoke runs a command the user filled in and confirmed. values are JSON,
// by option name. target is the post or person a context command is used on.
func (c *Client) Invoke(guild, channel string, cmd Command, values map[string]json.RawMessage, target, sessionID, nonce string) error {
	if !valid(cmd.ID) || !valid(cmd.Version) || !cmd.Supported() || (target != "") != (cmd.Kind != SlashCommand) || target != "" && !valid(target) {
		return errControl
	}
	options, ok := cmd.fill(values, "")
	if !ok {
		return errControl
	}
	data := map[string]any{"id": cmd.ID, "type": cmd.Kind, "name": cmd.Name, "version": cmd.Version, "options": options, "attachments": []any{}}
	if target != "" {
		data["target_id"] = target
	}
	return c.interactionRequest(guild, channel, cmd.App, 2, data, sessionID, nonce, nil)
}

// Suggest asks the app for values that continue text. The answer arrives on
// the Gateway session, so there must be one.
func (c *Client) Suggest(guild, channel string, cmd Command, values map[string]json.RawMessage, option, text, sessionID, nonce string) error {
	if !valid(cmd.ID) || !valid(cmd.Version) || cmd.Kind != SlashCommand || sessionID == "" || len(text) > 6000 {
		return errControl
	}
	typed := make(map[string]json.RawMessage, len(values)+1)
	for k, v := range values {
		typed[k] = v
	}
	typed[option], _ = json.Marshal(text)
	options, _ := cmd.fill(typed, option)
	data := map[string]any{"id": cmd.ID, "type": cmd.Kind, "name": cmd.Name, "version": cmd.Version, "options": options}
	return c.interactionRequest(guild, channel, cmd.App, 4, data, sessionID, nonce, nil)
}

// fill nests the values the way the command is built. It reports false when
// a required one is missing or a value belongs to no option.
func (cmd Command) fill(values map[string]json.RawMessage, focused string) ([]map[string]any, bool) {
	options, used, ok := []map[string]any{}, 0, true
	for _, o := range cmd.Options {
		v, set := values[o.Name]
		if !set {
			ok = ok && !o.Required
			continue
		}
		used++
		option := map[string]any{"type": o.Type, "name": o.Name, "value": v}
		if o.Name == focused {
			option["focused"] = true
		}
		options = append(options, option)
	}
	for i := len(cmd.Path) - 1; i >= 0; i-- {
		options = []map[string]any{{"type": cmd.Path[i].Type, "name": cmd.Path[i].Name, "options": options}}
	}
	return options, ok && used == len(values)
}
