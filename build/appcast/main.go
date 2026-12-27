// Command appcast writes the appcast that Sparkle reads to find a new
// version of Bench: an RSS feed with one item, the release, which names the
// update file (Bench.dmg), its length, and its EdDSA signature.
//
// The item's release notes have a section for the release, and, with
// -history, a section for each earlier release, newest first, so that a
// person who skipped versions sees all the changes since their version.
// Each section starts with a "## Bench <version>" heading. Bench's Sparkle
// delegate (internal/mac/updater_darwin.m) shows only the sections of
// versions newer than the one that is installed.
//
// The release workflow runs it after it signs Bench.dmg with Sparkle's
// sign_update, and signs the appcast with sign_update after it:
//
//	go run ./build/appcast -version 0.3.0 -min-system 14.0 \
//		-url https://github.com/itbm-labs/bench/releases/download/v0.3.0/Bench.dmg \
//		-link https://github.com/itbm-labs/bench/releases/tag/v0.3.0 \
//		-archive dist/Bench.dmg -signature <signature> -public-key <key> \
//		-notes notes.md -history releases.json -o dist/appcast.xml
//
// releases.json is the list of releases, as GitHub's API gives it
// (GET /repos/{owner}/{repo}/releases).
//
// It checks the signature against the file and the public key, so that a
// release with a wrong signature fails here, not on people's Macs.
//
// With -print-public-key, it reads a private key, as Sparkle's
// generate_keys -x writes it, from standard input instead, and prints its
// public key, for Info.plist's SUPublicEDKey. So the release workflow needs
// only the private key's secret.
//
// See docs/development.md#updates.
package main

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/itbm/bench/internal/update"
)

// item is what the appcast says about a release.
type item struct {
	// Version is the release's version, as CFBundleShortVersionString and
	// CFBundleVersion have it, such as 0.3.0.
	Version string
	// MinSystem is the oldest macOS that the release runs on, as
	// LSMinimumSystemVersion has it, such as 14.0.
	MinSystem string
	// URL is where Sparkle downloads the update file.
	URL string
	// Link is the release's page.
	Link string
	// Length is the update file's length in bytes.
	Length int64
	// Signature is the update file's EdDSA signature, in base64.
	Signature string
	// Notes are the release notes, in Markdown.
	Notes string
	// Date is when the release came out.
	Date time.Time
}

// versionPattern matches a version that Sparkle and update.Compare agree
// about: numbers with dots, and no pre-release suffix.
var versionPattern = regexp.MustCompile(`^\d+(\.\d+){1,2}$`)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "appcast:", err)
		os.Exit(1)
	}
}

// run runs the command with args.
func run(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("appcast", flag.ContinueOnError)
	var (
		it        item
		archive   = fs.String("archive", "", "the update file, to check its signature and length")
		publicKey = fs.String("public-key", "", "the EdDSA public key, in base64, as Info.plist's SUPublicEDKey has it")
		notes     = fs.String("notes", "", "a file of release notes, in Markdown")
		history   = fs.String("history", "", "a file of earlier releases, in JSON, as GitHub's API lists them, to add their notes")
		date      = fs.String("date", "", "when the release came out, in RFC 3339 (default now)")
		out       = fs.String("o", "", "the appcast to write (default standard output)")
		printKey  = fs.Bool("print-public-key", false, "read a private key from standard input, and print its public key")
	)
	fs.StringVar(&it.Version, "version", "", "the release's version, such as 0.3.0")
	fs.StringVar(&it.MinSystem, "min-system", "", "the oldest macOS that the release runs on, such as 14.0")
	fs.StringVar(&it.URL, "url", "", "where Sparkle downloads the update file")
	fs.StringVar(&it.Link, "link", "", "the release's page")
	fs.StringVar(&it.Signature, "signature", "", "the update file's EdDSA signature, as sign_update -p prints it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *printKey {
		private, err := io.ReadAll(io.LimitReader(stdin, 1<<10))
		if err != nil {
			return err
		}
		public, err := publicKeyOf(string(private))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, public)
		return err
	}

	for _, f := range []struct{ name, value string }{
		{"version", it.Version}, {"min-system", it.MinSystem}, {"url", it.URL}, {"link", it.Link},
		{"archive", *archive}, {"signature", it.Signature}, {"public-key", *publicKey},
	} {
		if f.value == "" {
			return fmt.Errorf("-%s is missing", f.name)
		}
	}
	if !versionPattern.MatchString(it.Version) {
		return fmt.Errorf("-version %q isn't a version such as 0.3.0", it.Version)
	}
	minSystem, err := systemVersion(it.MinSystem)
	if err != nil {
		return err
	}
	it.MinSystem = minSystem
	for _, u := range []string{it.URL, it.Link} {
		if !secure(u) {
			return fmt.Errorf("%q isn't an https:// address", u)
		}
	}
	data, err := os.ReadFile(*archive)
	if err != nil {
		return err
	}
	if err := verify(data, it.Signature, *publicKey); err != nil {
		return fmt.Errorf("%s: %w", *archive, err)
	}
	it.Length = int64(len(data))
	if *notes != "" {
		text, err := os.ReadFile(*notes)
		if err != nil {
			return err
		}
		it.Notes = string(text)
	}
	var earlier []earlierRelease
	if *history != "" {
		text, err := os.ReadFile(*history)
		if err != nil {
			return err
		}
		if earlier, err = earlierReleases(text, it.Version); err != nil {
			return fmt.Errorf("-history: %w", err)
		}
	}
	it.Notes = combine(it.Version, it.Notes, earlier)
	it.Date = time.Now().UTC()
	if *date != "" {
		if it.Date, err = time.Parse(time.RFC3339, *date); err != nil {
			return fmt.Errorf("-date: %w", err)
		}
	}
	feed := render(it)
	if *out == "" {
		_, err = stdout.Write(feed)
		return err
	}
	return os.WriteFile(*out, feed, 0o644)
}

// earlierRelease is an earlier release, from -history.
type earlierRelease struct {
	// Version is the release's version, such as 0.2.0.
	Version string
	// Notes are its notes, in Markdown.
	Notes string
}

// maxEarlier is how many earlier releases the notes have, so that the
// appcast stays small. Someone with an older version can still read them
// all on the releases page, which Sparkle's window links to.
const maxEarlier = 20

// earlierReleases returns the releases in a list from GitHub's API that are
// older than version, newest first: not drafts or pre-releases, which
// Sparkle never offers, and at most maxEarlier of them.
func earlierReleases(data []byte, version string) ([]earlierRelease, error) {
	var list []struct {
		Tag        string `json:"tag_name"`
		Body       string `json:"body"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("isn't a list of releases from GitHub: %w", err)
	}
	var out []earlierRelease
	for _, r := range list {
		v := strings.TrimPrefix(r.Tag, "v")
		if r.Draft || r.Prerelease || !versionPattern.MatchString(v) {
			continue
		}
		if c, err := update.Compare(v, version); err != nil || c >= 0 {
			continue
		}
		if slices.ContainsFunc(out, func(o earlierRelease) bool { return o.Version == v }) {
			continue
		}
		out = append(out, earlierRelease{Version: v, Notes: r.Body})
	}
	slices.SortFunc(out, func(a, b earlierRelease) int {
		c, _ := update.Compare(b.Version, a.Version)
		return cmp.Or(c, strings.Compare(b.Version, a.Version))
	})
	if len(out) > maxEarlier {
		out = out[:maxEarlier]
	}
	return out, nil
}

// combine returns the release notes of a version and the earlier releases,
// one section for each, newest first, each with a "## Bench <version>"
// heading. It returns nothing if no release has notes.
func combine(version, notes string, earlier []earlierRelease) string {
	sections := []earlierRelease{{Version: version, Notes: notes}}
	sections = append(sections, earlier...)
	var b strings.Builder
	some := false
	for _, s := range sections {
		text := clean(s.Notes, s.Version)
		if text == "" && s.Version != version {
			continue
		}
		some = some || text != ""
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("## Bench " + s.Version + "\n")
		if text != "" {
			b.WriteString("\n" + text + "\n")
		}
	}
	if !some {
		return ""
	}
	return b.String()
}

// headingPattern matches a Markdown heading of the kind that starts with #.
var headingPattern = regexp.MustCompile(`^(#{1,6})([ \t]|$)`)

// fencePattern matches a line that opens or closes a code block.
var fencePattern = regexp.MustCompile("^[ \\t]*(`{3,}|~{3,})(.*)$")

// clean returns a release's notes for its section: without the install
// steps that the release workflow puts between <!-- install --> and
// <!-- /install --> on the release's page, without a heading that only
// names the version, as the section has that heading, with the other
// headings a level lower than the section's, and without empty lines at the
// start and the end.
func clean(notes, version string) string {
	var lines []string
	skip := false
	fence := "" // The line of ` or ~ that opened the code block, if in one.
	for line := range strings.SplitSeq(notes, "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch strings.TrimSpace(line) {
		case "<!-- install -->":
			skip = true
			continue
		case "<!-- /install -->":
			skip = false
			continue
		}
		if skip {
			continue
		}
		if m := fencePattern.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "":
				fence = m[1]
			case m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "":
				// Only a line as long, of the same character and nothing
				// else, closes a code block.
				fence = ""
			}
		}
		if fence == "" {
			if m := headingPattern.FindStringSubmatch(line); m != nil {
				title := strings.TrimSpace(strings.Trim(strings.TrimSpace(line[len(m[1]):]), "#"))
				if title == "Bench "+version || title == "v"+version || title == version {
					continue
				}
				if len(m[1]) < 6 {
					line = "#" + line
				}
				if len(m[1]) < 2 {
					line = "#" + line
				}
			}
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// secure reports whether an address is an https:// one, or an http:// one
// on this Mac, which the update check on a macOS runner serves the update
// from (scripts/macos-update/run.sh).
func secure(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost"
	}
	return false
}

// systemVersion returns a macOS version with three parts, as Sparkle's
// sparkle:minimumSystemVersion has it: 14.0 becomes 14.0.0.
func systemVersion(v string) (string, error) {
	if !versionPattern.MatchString(v) {
		return "", fmt.Errorf("-min-system %q isn't a macOS version such as 14.0", v)
	}
	if strings.Count(v, ".") == 1 {
		v += ".0"
	}
	return v, nil
}

// publicKeyOf returns the public key, in base64, of a private key in one of
// the forms that Sparkle's generate_keys -x writes: base64 of a 32-byte
// seed, or, from keys that Sparkle made before 2.0.0, of 96 bytes that end
// with the public key.
func publicKeyOf(private string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(private))
	if err != nil {
		return "", errors.New("the private key isn't base64, as generate_keys -x writes it")
	}
	switch len(b) {
	case ed25519.SeedSize:
		public := ed25519.NewKeyFromSeed(b).Public().(ed25519.PublicKey)
		return base64.StdEncoding.EncodeToString(public), nil
	case 96:
		return base64.StdEncoding.EncodeToString(b[64:]), nil
	}
	return "", fmt.Errorf("the private key has %d bytes, want 32, or 96 for an old key", len(b))
}

// verify checks an EdDSA signature, in base64, of data, with a public key in
// base64.
func verify(data []byte, signature, publicKey string) error {
	key, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("the public key isn't 32 bytes in base64, as generate_keys prints it")
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("the signature isn't 64 bytes in base64, as sign_update -p prints it")
	}
	if !ed25519.Verify(key, data, sig) {
		return errors.New("the signature doesn't match the file and the public key")
	}
	return nil
}

// render returns the appcast for a release.
func render(it item) []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle">` + "\n")
	b.WriteString("  <channel>\n")
	b.WriteString("    <title>Bench</title>\n")
	b.WriteString("    <language>en</language>\n")
	b.WriteString("    <item>\n")
	element(&b, "title", "Bench "+it.Version)
	element(&b, "pubDate", it.Date.Format(time.RFC1123Z))
	element(&b, "link", it.Link)
	element(&b, "sparkle:version", it.Version)
	element(&b, "sparkle:shortVersionString", it.Version)
	element(&b, "sparkle:minimumSystemVersion", it.MinSystem)
	element(&b, "sparkle:fullReleaseNotesLink", releasesPage(it.Link))
	if strings.TrimSpace(it.Notes) != "" {
		b.WriteString(`      <description sparkle:format="markdown"><![CDATA[`)
		// A CDATA section ends at the first ]]>, so one in the notes is
		// split across two sections.
		b.WriteString(strings.ReplaceAll(it.Notes, "]]>", "]]]]><![CDATA[>"))
		b.WriteString("]]></description>\n")
	}
	b.WriteString(`      <enclosure url="` + attr(it.URL) + `" length="` + fmt.Sprint(it.Length) +
		`" type="application/octet-stream" sparkle:edSignature="` + attr(it.Signature) + `"/>` + "\n")
	b.WriteString("    </item>\n")
	b.WriteString("  </channel>\n")
	b.WriteString("</rss>\n")
	return b.Bytes()
}

// releasesPage returns the page of every release, from a release's page:
// .../releases/tag/v0.3.0 gives .../releases.
func releasesPage(link string) string {
	if before, _, ok := strings.Cut(link, "/releases/"); ok {
		return before + "/releases"
	}
	return link
}

// element writes an element of the item, with escaped text.
func element(b *bytes.Buffer, name, text string) {
	b.WriteString("      <" + name + ">")
	xml.EscapeText(b, []byte(text))
	b.WriteString("</" + name + ">\n")
}

// attr returns text escaped for an attribute in double quotes.
func attr(text string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(text))
	return b.String()
}
