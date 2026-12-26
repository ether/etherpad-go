// Package slidescli is "etherpad-go slides": a presentation as a folder of
// text files (lib/slidesfmt), pulled from a server and pushed back.
package slidescli

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ether/etherpad-go/lib/api/slidesio"
	"github.com/ether/etherpad-go/lib/slidesfmt"
	"go.yaml.in/yaml/v3"
)

const usage = `Usage: etherpad-go slides pull [options] <url> [folder]
       etherpad-go slides pull [options] [folder]
       etherpad-go slides push [options] [folder] [url]

Keeps a presentation in Git as a folder of text files: deck.yaml, one
Markdown file per slide and the images.

pull writes the presentation at <url> (https://pads.example.com/d/talk) into
a folder, by default one with its name. The folder remembers where it came
from: after that, pull and push need no address.

push merges what you changed in the folder into the presentation. What others
changed meanwhile stays, and the folder gets it too. With the address of a
presentation that does not exist yet, push makes it.

Options:
`

// originFile is where a folder remembers its presentation and its state.
const originFile = "etherpad.yaml"

type origin struct {
	URL      string `yaml:"url"`
	Revision int    `yaml:"revision"`
	Saved    string `yaml:"saved"`
}

// RunFromCLI runs the command and exits: 0 when it worked, 1 when not, 2 on
// a usage error.
func RunFromCLI(args []string) { os.Exit(Main(args, os.Stdout, os.Stderr, os.Getenv)) }

type command struct {
	out    io.Writer
	getenv func(string) string
	key    string // --apikey
	force  bool
}

var errUsage = errors.New("usage")

// Main is RunFromCLI without exiting.
func Main(args []string, out, errOut io.Writer, getenv func(string) string) int {
	cmd := &command{out: out, getenv: getenv}
	flags := flag.NewFlagSet("slides", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.StringVar(&cmd.key, "apikey", "", "a token (admin page or My tokens) with pad:read and pad:write, for servers that need a login\n(default: ETHERPAD_API_KEY, sent only to the server of <url> or ETHERPAD_URL)")
	flags.BoolVar(&cmd.force, "force", false, "pull: overwrite changes in the folder that were not pushed")
	flags.Usage = func() {
		fmt.Fprint(errOut, usage)
		flags.PrintDefaults()
	}
	var words []string
	for rest := args; ; { // options may stand anywhere
		if err := flags.Parse(rest); err != nil {
			return 2
		}
		if flags.NArg() == 0 {
			break
		}
		words, rest = append(words, flags.Arg(0)), flags.Args()[1:]
	}
	err := errUsage
	if len(words) > 0 {
		switch words[0] {
		case "pull":
			err = cmd.pull(words[1:])
		case "push":
			err = cmd.push(words[1:])
		}
	}
	if errors.Is(err, errUsage) {
		flags.Usage()
		return 2
	}
	if err != nil {
		fmt.Fprintln(errOut, "etherpad-go slides:", err)
		return 1
	}
	return 0
}

// split takes the address and the folder from the arguments.
func split(words []string) (address, dir string, err error) {
	for _, w := range words {
		switch {
		case strings.Contains(w, "://") && address == "":
			address = w
		case !strings.Contains(w, "://") && dir == "":
			dir = w
		default:
			return "", "", errUsage
		}
	}
	return address, dir, nil
}

func (cmd *command) pull(words []string) error {
	address, dir, err := split(words)
	if err != nil {
		return err
	}
	if dir == "" {
		dir = "."
		if address != "" {
			s, err := cmd.server(address, true)
			if err != nil {
				return err
			}
			dir = folderName(s.pad)
		}
	}
	from, err := readOrigin(dir)
	if err != nil {
		return err
	}
	given := address != ""
	if !given {
		if from == nil {
			return fmt.Errorf("%s does not say where it came from: give the address of the presentation", dir)
		}
		address = from.URL
	}
	s, err := cmd.server(address, given)
	if err != nil {
		return err
	}

	if !cmd.force {
		if err := cmd.nothingToLose(dir, from, s); err != nil {
			return err
		}
	}
	var state slidesio.FolderState
	if err := s.do(http.MethodGet, "/folder", nil, &state); err != nil {
		return err
	}
	if err := s.write(dir, &state); err != nil {
		return err
	}
	fmt.Fprintf(cmd.out, "%s: %d slides, revision %d\n", dir, len(state.Files)-1, state.Revision)
	return nil
}

// nothingToLose refuses to overwrite a folder with changes that are not on
// the server.
func (cmd *command) nothingToLose(dir string, from *origin, s *server) error {
	f, err := readFolder(dir)
	if err != nil {
		return err
	}
	if len(f.files) == 0 {
		return nil
	}
	if from == nil {
		return fmt.Errorf("%s holds a presentation that came from nowhere: push it, or overwrite it with --force", dir)
	}
	if from.URL != s.page {
		return fmt.Errorf("%s holds the presentation %s: choose another folder, or overwrite it with --force", dir, from.URL)
	}
	// Compared here: what was not pushed stays on this computer.
	mine, err := slidesfmt.Read(f.files, f.hashOf)
	if err != nil {
		return fmt.Errorf("cannot tell whether %s has changes of yours (overwrite it with --force): %w", dir, err)
	}
	for _, route := range []string{fmt.Sprintf("/folder?revision=%d", from.Revision), "/folder"} {
		var state slidesio.FolderState
		if err := s.do(http.MethodGet, route, nil, &state); err != nil {
			return err
		}
		base, err := slidesfmt.Read(state.Files, nil)
		if err != nil {
			return fmt.Errorf("the server's answer: %w", err)
		}
		if slidesfmt.Same(base, mine) {
			return nil
		}
	}
	return fmt.Errorf("%s has changes that are not on the server: push them, or overwrite them with --force", dir)
}

func (cmd *command) push(words []string) error {
	address, dir, err := split(words)
	if err != nil {
		return err
	}
	if dir == "" {
		dir = "."
	}
	from, err := readOrigin(dir)
	if err != nil {
		return err
	}
	if address == "" && from == nil {
		return fmt.Errorf("%s does not say where it came from: give the address of a new presentation", dir)
	}
	given := address != ""
	if !given {
		address = from.URL
	}
	s, err := cmd.server(address, given)
	if err != nil {
		return err
	}
	if from != nil && from.URL != s.page {
		from = nil // another presentation: only a new one will do
	}
	f, err := readFolder(dir)
	if err != nil {
		return err
	}
	if f.files[slidesfmt.DeckFile] == "" {
		return fmt.Errorf("%s has no %s", dir, slidesfmt.DeckFile)
	}

	var done slidesio.Pushed
	in := f.push(from)
	if err := s.do(http.MethodPost, "/folder", in, &done); err != nil {
		return err
	}
	if len(done.Missing) > 0 {
		for _, hash := range done.Missing {
			i := slices.IndexFunc(f.images, func(im image) bool { return im.hash == hash })
			if i < 0 {
				return fmt.Errorf("the image %s is neither in %s nor on the server", hash, filepath.Join(dir, slidesfmt.AssetDir))
			}
			if err := s.upload(dir, f.images[i]); err != nil {
				return fmt.Errorf("%s: %w", f.images[i].name, err)
			}
		}
		done = slidesio.Pushed{}
		if err := s.do(http.MethodPost, "/folder", in, &done); err != nil {
			return err
		}
	}
	if done.Folder == nil {
		return errors.New("the server did not take the images")
	}
	if err := s.write(dir, done.Folder); err != nil {
		return err
	}
	for _, n := range done.Notes {
		fmt.Fprintln(cmd.out, "note:", n)
	}
	fmt.Fprintf(cmd.out, "%s: %d changes pushed, revision %d\n", s.page, done.Changes, done.Folder.Revision)
	return nil
}

// --- the folder -----------------------------------------------------------------

type image struct{ name, hash string }

type folder struct {
	files  slidesfmt.Folder
	images []image
}

func (f *folder) hashOf(name string) (string, bool) {
	for _, im := range f.images {
		if im.name == name {
			return im.hash, true
		}
	}
	return "", false
}

func (f *folder) push(from *origin) slidesio.Push {
	in := slidesio.Push{Files: f.files, Assets: map[string]string{}}
	if from != nil {
		in.Base = &slidesio.State{Revision: from.Revision, Saved: from.Saved}
	}
	for _, im := range f.images {
		in.Assets[im.name] = im.hash
	}
	return in
}

// The folder may be a clone of somebody's repository: os.Root keeps every
// read and write inside it, also through symbolic links.

func readOrigin(dir string) (*origin, error) {
	b, err := readIn(dir, originFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var o origin
	if err := yaml.Unmarshal(b, &o); err != nil || o.URL == "" || o.Saved == "" {
		return nil, fmt.Errorf("%s is damaged (a merge conflict?): keep one of its versions", filepath.Join(dir, originFile))
	}
	return &o, nil
}

func readIn(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(name)
}

// readFolder reads what belongs to the presentation; other files do not
// matter. A folder without one is empty.
func readFolder(dir string) (*folder, error) {
	f := &folder{files: slidesfmt.Folder{}}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	b, err := root.ReadFile(slidesfmt.DeckFile)
	if err == nil {
		f.files[slidesfmt.DeckFile] = string(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, sub := range []string{slidesfmt.SlideDir, slidesfmt.AssetDir} {
		entries, err := fs.ReadDir(root.FS(), sub)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") || sub == slidesfmt.SlideDir && path.Ext(e.Name()) != ".md" {
				continue
			}
			b, err := root.ReadFile(sub + "/" + e.Name())
			if err != nil {
				return nil, err
			}
			if sub == slidesfmt.SlideDir {
				f.files[sub+"/"+e.Name()] = string(b)
			} else {
				f.images = append(f.images, image{e.Name(), hashOf(b)})
			}
		}
	}
	return f, nil
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var (
	slideFileRe = regexp.MustCompile(`^slides/[A-Za-z0-9_-]+\.md$`)
	assetNameRe = regexp.MustCompile(`^[0-9a-f]{64}\.[a-z]{1,8}$`)
	hashRe      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// write makes the folder the state the server gave. Images keep the names
// they have in the folder. The files come from the network: only names of
// the format are written. When something fails, the folder is as before.
func (s *server) write(dir string, state *slidesio.FolderState) (err error) {
	for hash, name := range state.Assets {
		if !hashRe.MatchString(hash) || !assetNameRe.MatchString(name) || !strings.HasPrefix(name, hash) {
			return fmt.Errorf("the server named an image %q", name)
		}
	}
	for file := range state.Files {
		if file != slidesfmt.DeckFile && !slideFileRe.MatchString(file) {
			return fmt.Errorf("the server named a file %q", file)
		}
	}
	have, err := readFolder(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	names := map[string]string{} // by hash
	for _, im := range have.images {
		if !assetNameRe.MatchString(im.name) || names[im.hash] == "" && strings.HasPrefix(im.name, im.hash) {
			names[im.hash] = im.name
			continue
		}
		// Named after another image, say after a tool changed it in place.
		if other, _, _ := strings.Cut(im.name, "."); other != im.hash && state.Assets[other] == im.name && state.Assets[im.hash] == "" {
			return fmt.Errorf("%s/%s is not the image its name says: rename it", slidesfmt.AssetDir, im.name)
		}
	}
	for _, sub := range []string{slidesfmt.SlideDir, slidesfmt.AssetDir} {
		if sub == slidesfmt.AssetDir && len(state.Assets) == 0 {
			continue
		}
		if err := root.MkdirAll(sub, 0o777); err != nil {
			return err
		}
	}

	c := &changes{root: root}
	defer func() {
		if err != nil {
			c.undo()
		}
	}()
	// First everything that can fail for long: the images from the server.
	for hash, name := range state.Assets {
		if names[hash] != "" {
			continue
		}
		data, err := s.request(http.MethodGet, "/assets/"+hash, "", nil)
		if err != nil {
			return fmt.Errorf("image %s: %w", name, err)
		}
		if hashOf(data) != hash {
			return fmt.Errorf("image %s arrived damaged", name)
		}
		if err := c.stage(slidesfmt.AssetDir+"/"+name, data); err != nil {
			return err
		}
		names[hash] = name
	}
	for file, text := range state.Files {
		if file != slidesfmt.DeckFile {
			text = renamed(text, state.Assets, names)
		}
		// Unchanged files keep their time, and their line ends.
		if strings.ReplaceAll(have.files[file], "\r\n", "\n") != text {
			if err := c.stage(file, []byte(text)); err != nil {
				return err
			}
		}
	}
	o, err := yaml.Marshal(origin{s.page, state.Revision, state.Saved})
	if err != nil {
		return err
	}
	head := "# Written by \"etherpad-go slides\". Commit it: push needs it to merge.\n"
	if err := c.stage(originFile, append([]byte(head), o...)); err != nil {
		return err
	}

	for file := range have.files {
		if _, ok := state.Files[file]; !ok {
			c.remove = append(c.remove, file)
		}
	}
	for _, im := range have.images {
		// Images under a hash's name are pull's own: they go when nobody
		// uses them, or when the server has them and they go by another
		// name. Those with a name of their own are the person's.
		_, used := state.Assets[im.hash]
		own := strings.HasPrefix(im.name, im.hash)
		name := slidesfmt.AssetDir + "/" + im.name
		if assetNameRe.MatchString(im.name) && (own && !used || used && names[im.hash] != im.name) && !c.writes(name) {
			c.remove = append(c.remove, name)
		}
	}
	return c.commit()
}

// changes are changes of files that happen together or not at all: new files
// are complete under other names before the first old one goes.
type changes struct {
	root   *os.Root
	staged [][2]string // the temporary name, the name
	remove []string
	back   [][2]string // old files: the temporary name, the name
	made   []string
}

func (c *changes) temp() string { return ".slides-" + rand.Text() }

func (c *changes) writes(name string) bool {
	return slices.ContainsFunc(c.staged, func(s [2]string) bool { return s[1] == name })
}

func (c *changes) stage(name string, data []byte) error {
	mode := os.FileMode(0o666)
	if st, err := c.root.Stat(name); err == nil {
		mode = st.Mode().Perm()
	}
	tmp := path.Join(path.Dir(name), c.temp())
	c.staged = append(c.staged, [2]string{tmp, name})
	return c.root.WriteFile(tmp, data, mode)
}

func (c *changes) commit() error {
	aside := func(name string) error {
		if st, err := c.root.Lstat(name); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		} else if st.IsDir() {
			return fmt.Errorf("%s is a folder", name)
		}
		tmp := path.Join(path.Dir(name), c.temp())
		if err := c.root.Rename(name, tmp); err != nil {
			return err
		}
		c.back = append(c.back, [2]string{tmp, name})
		return nil
	}
	for _, name := range c.remove {
		if err := aside(name); err != nil {
			return err
		}
	}
	for _, s := range c.staged {
		if err := aside(s[1]); err != nil {
			return err
		}
		if err := c.root.Rename(s[0], s[1]); err != nil {
			return err
		}
		c.made = append(c.made, s[1])
	}
	for _, b := range c.back {
		_ = c.root.Remove(b[0])
	}
	return nil
}

func (c *changes) undo() {
	for _, name := range c.made {
		_ = c.root.Remove(name)
	}
	for _, b := range c.back {
		_ = c.root.Rename(b[0], b[1])
	}
	for _, s := range c.staged {
		_ = c.root.Remove(s[0])
	}
}

// renamed puts the folder's names of the images into the front matter.
func renamed(text string, assets, names map[string]string) string {
	head, body, ok := strings.Cut(text, "\n---\n")
	if !ok {
		return text
	}
	for hash, name := range assets {
		if local := names[hash]; local != "" && local != name {
			quoted, _ := json.Marshal(local)
			for _, written := range []string{`"` + name + `"`, name} {
				head = strings.ReplaceAll(head, "asset: "+written, "asset: "+string(quoted))
			}
		}
	}
	return head + "\n---\n" + body
}

func folderName(pad string) string {
	name := regexp.MustCompile(`[^\pL\pN._-]+`).ReplaceAllString(pad, "-")
	if name = strings.Trim(name, ".-"); name == "" {
		return "presentation"
	}
	return name
}

// --- the server -----------------------------------------------------------------

type server struct {
	page string // the address of the presentation, as the folder remembers it
	api  string
	pad  string
	auth string
	http *http.Client
}

// server is the one of an address. The address of a folder may come from
// someone else (a cloned repository), so it does not get the token from the
// environment, unless ETHERPAD_URL names the same server.
func (cmd *command) server(address string, typed bool) (*server, error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%q is no address of a presentation", address)
	}
	base, pad, ok := strings.Cut(u.EscapedPath(), "/d/")
	pad = strings.TrimSuffix(pad, "/")
	if !ok || pad == "" || strings.Contains(pad, "/") {
		return nil, fmt.Errorf("%q is no address of a presentation: it should look like https://pads.example.com/d/talk", address)
	}
	name, err := url.PathUnescape(pad)
	if err != nil {
		return nil, fmt.Errorf("%q is no address of a presentation", address)
	}
	root := u.Scheme + "://" + u.Host + base
	s := &server{page: root + "/d/" + pad, api: root + "/d/" + pad, pad: name, http: &http.Client{Timeout: 2 * time.Minute}}
	key := cmd.key
	if key == "" {
		if env, err := url.Parse(cmd.getenv("ETHERPAD_URL")); typed || err == nil && env.Host == u.Host && env.Scheme == u.Scheme {
			key = cmd.getenv("ETHERPAD_API_KEY")
		}
	}
	if key != "" {
		s.auth = "Bearer " + key
		s.api = root + slidesio.TokenPath + pad
	} else if u.User != nil {
		// Never kept in the folder.
		password, _ := u.User.Password()
		r := http.Request{Header: http.Header{}}
		r.SetBasicAuth(u.User.Username(), password)
		s.auth = r.Header.Get("Authorization")
	}
	return s, nil
}

func (s *server) do(method, route string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	b, err := s.request(method, route, "application/json", body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s did not answer like an Etherpad with presentations", s.page)
	}
	return nil
}

func (s *server) upload(dir string, im image) error {
	data, err := readIn(dir, slidesfmt.AssetDir+"/"+im.name)
	if err != nil {
		return err
	}
	_, err = s.request(http.MethodPost, "/assets", "application/octet-stream", data)
	return err
}

func (s *server) request(method, route, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequest(method, s.api+route, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if s.auth != "" {
		req.Header.Set("Authorization", s.auth)
	}
	res, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 512<<20))
	if err != nil {
		return nil, err
	}
	switch text := strings.TrimSpace(string(b[:min(len(b), 2000)])); {
	case res.StatusCode == http.StatusOK:
		return b, nil
	case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%s does not allow this (%d): give a token that may use the presentation, with --apikey, or with ETHERPAD_API_KEY and ETHERPAD_URL", s.page, res.StatusCode)
	case res.StatusCode < 500 && text != "" && !strings.HasPrefix(text, "<"):
		return nil, errors.New(text)
	default:
		return nil, fmt.Errorf("%s answered %s", s.page, res.Status)
	}
}
