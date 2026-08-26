package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The one-way door out of <root>/.telar/telar.toml.
//
// It runs by itself, the first time a daemon or a command asks for the config of a repo the store
// has never heard of. That is deliberate: the alternative is a `telar migrate` somebody has to know
// about, and four loops that stop dispatching the moment the binary is replaced.
//
// The toml is left exactly where it is. It is a committed file in somebody's repository and
// deleting it is not telar's call — but it is no longer read, and that is worth saying out loud
// once, at the moment it stops being true.
func migrateRepo(root string) (*Config, error) {
	path := legacyConfigPath(root)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("%s has no config in %s, and no .telar/telar.toml to convert from — "+
			"run `telar init` there first", root, StorePath())
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	c, err := parseConfig(data, path)
	if err != nil {
		return nil, err
	}
	carryNotes(c, string(data))
	c.Root = root
	if err := c.validate(path); err != nil {
		return nil, err
	}
	if err := c.Save(root); err != nil {
		return nil, err
	}
	if err := markMigrated(root); err != nil {
		return nil, fmt.Errorf("converted %s but could not record the conversion in %s: %w",
			path, StorePath(), err)
	}
	fmt.Fprintf(os.Stderr, "converted %s into %s. telar reads the store from now on: that file is "+
		"still in your repository and no longer changes anything\n", path, StorePath())
	return c, nil
}

func legacyConfigPath(root string) string { return filepath.Join(root, ".telar", "telar.toml") }

// carryNotes moves the comments of a telar.toml into the `note` of whatever they were written
// above. Nothing else in the conversion can lose anything —every key has somewhere to land— but the
// comments are most of that file and all of its reasoning: which incident bought a limit, why one
// role stays on a model everything else left. A conversion that dropped them would be trading a
// repository's operating memory for a tidier format.
//
// A comment belongs to the next thing the file names. Blank lines do not break that: the toml telar
// ships separates a paragraph from the block it explains, and treating that gap as the end of the
// comment would leave the paragraph attached to nothing.
func carryNotes(c *Config, text string) {
	var held []string
	take := func() string {
		note := strings.TrimSpace(strings.Join(held, "\n"))
		held = nil
		return note
	}
	add := func(into *string, note string) {
		if note == "" {
			return
		}
		if *into != "" {
			*into += "\n\n"
		}
		*into += note
	}
	// The section is tracked the way the parser tracks it, and for the same reason: after the first
	// `[[role]]` the file never goes back to having no block open, so "are we in a role" is a
	// question only the CURRENT section can answer. Reading it off a counter attached every key of
	// every later block to the last role.
	section, role, level, provider := "", -1, -1, -1
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if comment, ok := strings.CutPrefix(line, "#"); ok {
			held = append(held, strings.TrimSpace(comment))
			continue
		}
		if line == "" {
			continue
		}
		line, inline := splitInlineComment(line)
		if inline != "" {
			held = append(held, inline)
		}
		switch {
		case line == "[[role]]":
			section, role = "role", role+1
			if role < len(c.Roles) {
				add(&c.Roles[role].Note, take())
			}
		case line == "[[complexity]]":
			section, level = "complexity", level+1
			if level < len(c.Levels) {
				add(&c.Levels[level].Note, take())
			}
		case line == "[[provider]]":
			section, provider = "provider", provider+1
			if provider < len(c.Providers) {
				add(&c.Providers[provider].Note, take())
			}
		case strings.HasPrefix(line, "["):
			section = "table"
			add(&c.Note, labelled(strings.Trim(line, "[]"), take()))
		// A comment above a key inside a block explains that block, and above a top-level key it
		// explains the repository. `ui` in the file this was written for carries twenty lines of
		// exactly that, and they are the reason the loop is set up the way it is.
		case section == "role" && role < len(c.Roles):
			add(&c.Roles[role].Note, take())
		case section == "complexity" && level < len(c.Levels):
			add(&c.Levels[level].Note, take())
		case section == "provider" && provider < len(c.Providers):
			add(&c.Providers[provider].Note, take())
		default:
			// A paragraph above a top-level key explains THAT key, and the repo's note is one
			// field: dropped in whole, "Runs at a time. Every run is another API quota" arrives
			// having lost the only thing that made it actionable, which is that it is about
			// `max_parallel`. Naming the key back is the cheapest way to keep it worth reading.
			key, _, _ := strings.Cut(line, "=")
			add(&c.Note, labelled(strings.TrimSpace(key), take()))
		}
	}
	add(&c.Note, take())
}

// splitInlineComment takes the comment off the end of a key line, honouring quotes the way
// tomlValue does: a `#` inside a quoted value is part of the value. The parser strips inline
// comments before anything reads them, so this pass is the only chance one has of surviving —
// and a comment written beside its key instead of above it used to be lost for good.
func splitInlineComment(line string) (string, string) {
	quoted := false
	for i, r := range line {
		switch r {
		case '"':
			quoted = !quoted
		case '#':
			if !quoted {
				return strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
			}
		}
	}
	return line, ""
}

func labelled(what, note string) string {
	if note == "" || what == "" {
		return note
	}
	return what + ": " + note
}
