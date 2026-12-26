# Presentations in Git

`etherpad-go slides` keeps a presentation as a folder of text files, so that you can commit it,
read its diffs and edit it with any editor. No zip files, and images are real files.

```sh
etherpad-go slides pull https://pads.example.com/d/talk   # makes the folder talk/
cd talk && git add -A && git commit -m "Talk"

# edit slides/02-numbers.md …
etherpad-go slides push
git add -A && git commit -m "New numbers"
```

- **`pull <url> [folder]`** writes the presentation into a folder. Inside it, plain `pull` updates it.
  If you changed something and did not push it, `pull` stops instead of overwriting it (`--force`
  overwrites).
- **`push`** merges your changes into the presentation. People who have it open see them at once.
  Afterwards the folder has the others' changes too: commit it after the push.
- **`push <folder> <url>`** makes a new presentation from a folder, if there is none at that address.

## What happens when others change it too

`etherpad.yaml` remembers which revision the folder was written from. `push` therefore knows what
*you* changed, and leaves alone what you did not:

- Texts are merged like in the editor: both can change the same text box.
- A slide or element you deleted, but someone changed meanwhile, stays.
- One that was deleted meanwhile, but you changed, comes back.
- If both changed the same property (say, a colour), yours counts.

`push` tells you about the last three. If a push breaks off, push again: it goes on where it
stopped. Commit `etherpad.yaml`. After a merge conflict in it, keep either version whole; the
safest is the older revision.

## Servers with a login

Give a token (admin page: *Tokens*, or *My tokens* in the profile menu) with the scopes `pad:read`
and `pad:write` (`pad:create` for new presentations):

```sh
export ETHERPAD_URL=https://pads.example.com
export ETHERPAD_API_KEY=ep_…
```

or `--apikey`. The token from the environment goes only to the server you typed or to
`ETHERPAD_URL`, never to an address that merely stands in a folder.

## The files

```
deck.yaml            title, size, theme and the order of the slides
etherpad.yaml        where the folder came from
slides/01-intro.md   one file per slide
assets/              the images
```

The number in a slide's file name follows the order in `deck.yaml`, which is the one that counts.
To add a slide, add a file with a new `id` and list the id in `deck.yaml`; the next push gives the
file its name. Other files in the folder (a README) are left alone.

A slide begins with its elements, bottom first, and then has the text of each text box or shape
under its id, and the speaker notes:

```markdown
---
id: intro
layout: title
elements:
  - {id: title, type: text, x: 192, y: 324, w: 1536, h: 216, fontSize: 80, align: center, role: title}
  - {id: logo, type: image, x: 1700, y: 40, w: 160, h: 90, asset: logo.png, alt: Our logo}
---

<!-- title -->
# Quarterly report **Q3**

<!-- notes -->
Welcome everyone, then straight to the numbers.
```

| Field | For | Values |
| --- | --- | --- |
| `id`, `type` | all | letters, digits, `_`, `-`; `text`, `shape`, `image`, `line` |
| `x`, `y`, `w`, `h`, `rot` | all | pixels of the slide (`size`), degrees |
| `shape` | shapes, lines | `rect`, `roundRect`, `ellipse`, `triangle`, `diamond`, `rightArrow`, `leftArrow`, `star5`, `callout`; `line`, `arrow` |
| `fill`, `stroke`, `strokeWidth` | shapes, lines | colours need quotes: `"#ff0000"` |
| `fontSize`, `color`, `font`, `align`, `valign` | texts | `left`, `center`, `right`, `justify`; `top`, `middle`, `bottom` |
| `role` | text boxes | `title`, `subtitle`, `body` |
| `asset`, `alt` | images | a file in `assets/` (PNG, JPEG or GIF, up to 4 MB), a description |

A slide may also have `background` and `hidden: true`.

The Markdown knows `**bold**`, `*italic*`, `~~struck~~`, `<u>underlined</u>`, lists with `- ` and
`1. `, and `> ` for an indented line; four spaces go one level deeper. Each line of the file is a
line on the slide. `\` in front of a character takes away its meaning. Headings, links, code and
tables are plain text; only the first line of a title has a `# `, which is not part of the text.
