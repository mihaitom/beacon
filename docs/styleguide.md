# Beacon style guide

What the app is supposed to look like, in one place. It exists because the
same four lines of "panel" CSS had been written five times with three
different radii, and each new dialog started by copying whichever one its
author happened to have open - which is how a sheet ends up looking almost,
but not quite, like the page behind it.

The shared classes in `src/renderer/src/assets/base.css` are the actual
source of truth; this file says when to reach for which, and records the
decisions that are not obvious from reading the CSS. If a rule here and the
code disagree, the code is right and this file is stale - fix it.

**To look at it rather than read it:** open `docs/styleguide.html` in a
browser. It loads that same `base.css`, so every panel, heading and row on it
is drawn by the rules the app actually uses and cannot drift from them.
`node scripts/render-styleguide.mjs` turns that page into a PNG and a PDF
(into `dist/styleguide/`, which is git-ignored on purpose - the picture goes
stale, the page does not).

Two standing rules that predate the rest:

- **No Vuetify utility classes in templates.** `d-flex`, `align-center`,
  `w-100`, `mb-4` and friends do not appear in Beacon's markup. Layout goes
  in a scoped `<style>` block, where it can carry a name and a comment.
  Vuetify's _type_ classes (`text-body-small`, `text-medium-emphasis`) are
  the exception - they are the app's type scale, not layout.
- **Every rule earns a comment when the reason isn't visible.** The number
  is rarely the interesting part; why that number is.
- **Look for the Vuetify component before building the behaviour.** Beacon
  ships Vuetify already; a component from it arrives tested, keyboard- and
  screen-reader-aware, and maintained by someone else. Build our own only
  where none fits, and say in a comment which one was considered and why it
  did not. The scrolling shelves are the standing example of getting this
  wrong: `AlbumShelf`/`CardShelf` hand-roll the row, the chevrons and the
  logic that dims them at each end (`shelfScrollEdges.ts`), all of which
  `v-slide-group` does out of the box - it has `show-arrows`, its own
  overflow detection and a `--disabled` state per arrow. What it does not
  have is the grid toggle and the heading row, which is the only part that
  was ever ours to write.

---

## Naming

Class names are read by more than this app. Cookie-banner filter lists
(uBlock/AdGuard "annoyances") hide whole families of names outright and with
`!important`, so no stylesheet here can win them back: `.privacy-note` is one
of them, and it cost a section of the privacy sheet its visibility in the web
build while looking perfectly fine in Electron, where no extension runs.

Before naming anything after privacy, consent, cookies, banners, ads or
notices, check it against those lists - or sidestep the question by naming
the thing for what it holds (`.privacy-builds`) rather than for what kind of
notice it is.

Request paths are read by the same lists. A `/tracks` segment is treated as a
tracker endpoint and had the playlist builder's calls blocked before they
reached connect, so those routes are `/deezer/songs` and
`/listenbrainz/songs`. A path is named against those lists the way a class
name is.

## Palette

There are four themes and any number made from two colours, picked per device
in Settings → Appearance (`plugins/theme.ts`, kept in `stores/appearance.ts`):
Beacon (the default) and Graphite are dark, Paper and Glacier are light. **So
no colour is written down in a component.** A white is
`rgba(var(--v-theme-on-surface), x)`, the accent `rgba(var(--v-theme-primary), x)`,
the page `rgb(var(--v-theme-background))`, the frame `color="chrome"` or
`var(--beacon-chrome)`. Black stays black where it is a shadow or a scrim
over a picture, and so does the dark pill behind a button on a cover. A `<canvas>` cannot read a variable: it takes the accent from
`services/appAccent.ts` and looks its text colour up on its own element (see
`WaveformBars.vue`).

Beacon's values, which the others mirror step for step:

| Token                                    | Value                                         | What it is                                                                                       |
| ---------------------------------------- | --------------------------------------------- | ------------------------------------------------------------------------------------------------ |
| `background`                             | `#12141C`                                     | The page                                                                                         |
| `surface`                                | `#1A1D27`                                     | Cards, dialogs, menus                                                                            |
| `surface-bright`                         | `#232733`                                     | A surface on a surface                                                                           |
| `chrome`                                 | `#0B0D13`                                     | The always-visible frame (nav rail, app bar, player bar, phone tab bar) - one shade off the page |
| `primary`                                | `#F5A94E`                                     | The beacon's amber. Signal, never decoration                                                     |
| `secondary`                              | `#5B84B1`                                     | The cool counterpart, used sparingly                                                             |
| `error` / `warning` / `info` / `success` | `#E5484D` / `#F2A93B` / `#5B84B1` / `#5FB489` | States                                                                                           |

A light theme's accent reaches 4.5:1 against its page; the amber gets about
2:1 on white, which is why Paper's is a copper of the same hue. The self-made
theme derives its surfaces and frame from the background (lighter steps on a
dark one, darker on a light one) and warns, without refusing, when the
accent falls under 3:1.

### What stays dark on a light theme

The artwork headers (`DetailHeader`, `HeroBand`) and Now Playing put white
text over a darkened picture, which a light page around them does not
change. They are drawn in the theme's _night_
(`nightTheme()`: Beacon's surfaces with the theme's accent lifted to read on
them; a dark theme is its own night): the root element carries the
`v-theme--<night>` class for the CSS variables and its own text colour, and
a `<v-theme-provider>` inside it gives the Vuetify components the same
theme. Inside, as rather than around the root, so the component keeps one
root element.

The artist and album pages (`DetailPageBackdrop` with `DetailHero`) are the
exception: their photo runs on behind the page as on a dark theme, shaded
towards the page's own background instead of towards black, so the header
takes the light theme's dark text. Fanart.tv's clear logos, drawn for dark
backgrounds, get a dark outline shadow there.

The party guest page has no themes: it is Beacon's colours. The Remote
Control follows the app it controls: every snapshot carries the theme's
palette as plain hex values (`remotePalette()`), which the phone's
`js/theme.js` writes into `app.css`'s variables and remembers for the next
reload. Its Now Playing has no picture behind it, so it needs no night.

Plus the chrome tokens in `base.css`:

| Token                        | Value                | What it is                                                    |
| ---------------------------- | -------------------- | ------------------------------------------------------------- |
| `--beacon-chrome`            | the theme's `chrome` | The frame, for CSS that can't take Vuetify's `color="chrome"` |
| `--beacon-hairline`          | the accent at 0.14   | Every border and divider in the app                           |
| `--beacon-hover`             | the accent at 0.07   | The one hover tint for list rows                              |
| `--beacon-player-bar-height` | `88px`               | Must match PlayerBar's own `height`                           |

The accent is the app's signal colour: an active nav item, a selected segment, an
eyebrow, a divider. It is not a fill - nothing large is amber.

One exception to theme tokens: the record on the Stats page and the objects of
its milestone moments (disc, tape reel, cassette) are objects, not interface. Vinyl, silver, gold and foil keep their own
colours on every theme, and only the grooves' markings use the accent. The
full records on the shelf below it are objects too, in the metal of their tier.

The mood and theme tiles on Home (`MixTiles.vue`) are the other: each keeps two
hues of its own on every theme, because the colour names the mood rather than
marking anything in the interface. They tint the surface and the mood's
symbol; the label stays the theme's text colour, so it reads on light and
dark themes alike. They move only for a reason - hover, a mix loading, and
the bars of the mood that is playing, which stop while it is paused.

## Type

| Class            | Face                                      | Where                                                |
| ---------------- | ----------------------------------------- | ---------------------------------------------------- |
| `.display-title` | Georgia serif, 600                        | Hero moments only (HeroBand, a dialog's subject)     |
| `.detail-title`  | Georgia serif, 600, 2.25rem               | The name at the top of an album/artist/playlist page |
| `.page-title`    | Inter, 1.5rem, 600                        | A view's own name                                    |
| `.section-title` | Inter, 1.15rem, 600, **lit mark**         | A section _of a page_                                |
| `.panel-title`   | `.eyebrow-label` type + trailing hairline | A section _inside_ a panel or dialog                 |
| `.eyebrow-label` | 0.72rem, 700, 0.12em, amber               | The small label above a title                        |

Body text stays on Vuetify's scale: `text-body-medium`, `text-body-small`,
`text-medium-emphasis` for the quieter line.

The Stats hero's display is the one exception to the faces above: it reads in
VT323, as a device's own display would, and nothing else uses it.
Dancing Script is likewise only for the lyrics the light writes in Milkdrop's
Strange Attractors, and Permanent Marker, Rock Salt, Covered By Your Grace and
Nothing You Could Do only for the lettering in its Ink & Paper.

Inter is bundled (`@fontsource-variable/inter`, imported in `main.css`) and
reaches Vuetify through `--v-font-body`/`--v-font-heading` in `base.css`.
Without those two variables every Vuetify component and type class stays on
Roboto, whatever `body` says.

Buttons are written in sentence case ("Shuffle all", not "SHUFFLE ALL"). The
all-caps button is Material's 2015 voice; small caps belong to the eyebrow
label and the column headings, where they mark a label rather than an
action.

The serif face is the app's signature and is rationed deliberately - two or
three per screen at most, never for a label or a row. Now Playing has the
song title in it, and the line a Milkdrop preset's name and captions show
in while it shows (the Fractal Zoom's "Mandelbrot set", "Seahorse Valley") -
not the zoom beside it.

### The one type floor

Anything the reader can put a cursor in - a search box, a form field - keeps
its **input text at 16px or larger**, whatever the surrounding type scale is.
Below that, a phone browser zooms the page in when the field takes focus, and
it does not zoom back out when the field is left: the screen behind it stays
oversized until somebody pinches it back by hand. Half of Beacon runs on a
phone, so this applies to every field in the app rather than to the mobile
shell alone.

The panel around it is free to stay smaller - only the control that takes
focus has to clear the bar. `RadioTitleLog.layout.browser.test.ts` measures
the computed size of one, since this is a rule jsdom cannot check.

### Column headings

A song table's column labels wear the same small-label shape as
`.eyebrow-label` - upper case, tracked, 700 - but in muted white, not amber.
Amber is the signal colour and there are eight of these; it goes to the one
heading that is actually saying something, the column the list is sorted by.
Sentence case at body size, which is what these were, makes the header read
as one more row of the list.

Watch the control: each heading is a `<button>`, and a form control inherits
neither `text-transform` nor `letter-spacing` (the UA stylesheet resets both,
and `font: inherit` covers neither). Both have to be handed down explicitly -
see `SongTableHeader.vue` and its layout test.

Which columns there are is the reader's own choice, not the page's: the
headings carry a picker (right-click, or the button at the row's right edge)
writing to one app-wide selection, and a page only ever _vetoes_ a column
that would say nothing on it - an album's tracklist has no "Album" column.
Every column is one entry in `services/library/songColumns.ts`: its label,
its width, the floor under that width, its alignment, what its cell says and
what it sorts by. Add a column there and the heading row, the rows and the
loading skeleton all grow it together; a width written into a stylesheet
instead is a heading standing over the wrong column, which is what the
layout test measures.

Two things decide a column's width, and the heading is usually the wider of
them: "Plays" is five characters and "Reproducciones" is fourteen, over a
three-digit number. The widths in the registry were measured in a real
browser across all five languages, with roughly 10px of headroom each. They
were measured before the app bundled Inter, when every platform resolved the
stack to a slightly different face; the headroom still covers Inter. Where the field's own name is simply too long for
a column - "Frequenza di campionamento" - the column gets a shorter label of
its own under `library.*` and the dialog keeps the full one. A heading that
still does not fit ends in an ellipsis and carries a `title`, rather than
running into the next column.

One column is measured rather than fixed: the trailing cell holding the
rating, the favorite heart and the row menu is only as wide as what the
connected server actually puts in it (`actionsColumnFor()`), since Jellyfin
has no star rating and Plex no heart. Right-aligned columns are all figures
and are set in `tabular-nums`, or the column wobbles as it scrolls.

The floor matters as much: without a `min-width`, flex-shrink takes the text
columns to nothing long before a fixed one gives up a pixel, so switching on
enough columns left the title column 1px wide. A table that no longer fits
is allowed to be wider than the window instead - the page scrolls sideways,
which the reader can see and undo by switching a column off.

### The two section headings

`.section-title`'s little lit mark is the same beacon-glow as the nav rail's
active indicator. It marks a section of a **page**. `.panel-title` is the
second level, for a group of fields **inside** a surface: the amber eyebrow
with a hairline carrying it to the far edge.

```html
<h2 class="section-title">Playback</h2>
<!-- a page's section -->
<h3 class="eyebrow-label panel-title">Audio</h3>
<!-- a panel's section -->
```

Giving every group of four fields a lit mark is what would drain the mark of
meaning, which is why the dialog level is a different, quieter thing rather
than the same heading at a smaller size.

### Settings tabs

The Settings page groups its sections into tabs (`views/SettingsView.vue`):
General (account, who may sign in, language, appearance), Playback, Casting, Library,
Tags & files (how the own library names files, and what matching tags goes
by), Services (what Beacon looks up outside, and the keys and names it needs),
Connections (the Beacon server, apps and devices), System and About Beacon. A tab is named after what its
settings are about, never after who may change them: there is no
"Advanced" tab to collect whatever is left over. The tab is part of the
address (`/settings/casting`), so a link or a help page can open the right
one; without one, Settings opens on General. A newer version of Beacon
shows as a card above the tabs, on every tab, for as long as there is one -
the dot on the Settings button points at it wherever Settings opens.

What only an administrator may change sits in the tab it belongs to and
keeps itself out of everyone else's way, and a tab left with nothing in it
for this account is not offered (Library, for a Navidrome account that may
neither scan nor set up external sources; Tags & files, for everyone but
an administrator of Beacon's own library):
a section with nothing to show for this account hides itself (the log
level, the casting permissions) or is left out by the page (the API keys
and AudioMuse, `managesInstallation` in the auth store). On the desktop
app, which runs a single-user backend of its own, that is always shown,
whatever the media account's admin flag says. There is no separate "show
advanced features" switch. Every panel stays mounted (`eager` on the
`v-tabs-window-item`), because each section loads its own state when
created and unmounting it on a switch would re-fetch that on every visit
and lose a half-filled form.

In the phone shell there is no tab bar: eight tabs in a strip show two and a
half of them, cut off mid-word, and say nothing about what else there is.
`/settings` is a list of the tabs instead, grouped the way a phone's own
settings are (how Beacon plays; what it reaches outside; the app itself),
each row with its icon in the cast sheet's small tile. A row opens the tab
as a page (`/settings/casting`) under the same "Settings" title with a back
chevron; the sections name what is on it. The list marks About with the
update dot rather than jumping there, since a phone has no tab bar to show
where it went.

Where the page itself is at least 880px wide (200px tab column, 40px gap,
the narrow layout's 640px), the bar becomes a vertical, sticky column on the
left with an icon per tab, and the settings column grows to 720px. Measured
on the page, not the viewport: the desktop shell never switches to the
phone layout, and its sidebar and queue take their share of the window
first. Narrower than that, it is the 640px column with the bar on top.

The bar is Vuetify's `v-tabs` with `color="primary"`, so the active
indicator is the app's amber. Its labels are reset to the app's own body
weight and case (`text-transform: none`, no letter-spacing) because the
default wide-tracked, capitalised treatment reads as stock Material next to
the app's headings.

Every button on the Settings page is a pill, whatever its variant: the filled
primary action, a tonal Reset or Revoke, a text Help link. The page puts those
three in the same panel, and on the default 4px square they read as three
different button systems - which is how one section ended up with a pill Add
beside a square Revoke. Icon-only buttons are circles already. A dialog opened
from the page keeps the app-wide footer (text buttons, see Dialogs).

The tools page (`views/ToolsView.vue`) borrows the same bar, horizontal across
the whole page: one tool at a time, all of them in one column. A tool opens
with `ToolHead.vue`: a panel saying in a sentence or two what it does, with its
one main action at the right and, where there are any, its choices below. The
tab already names the tool, so nothing repeats the name, and what needs more
words is in the help behind the "?". What it is about follows as a list or as
cards. Lists are 1200px wide at most; covers and cards fill the page. While
something runs, `ToolProgress.vue` says what and how far, with the ways to stop
it. What came of an action is a toast, a question before one `AskDialog.vue`, with a row to tick
for each part of it that can be left out.
A list to work through is `ListAndDetail.vue`: the list on the left, all about
the current entry beside it, so that nothing unfolds and the list never jumps.
Below 760px of its own width there is one at a time, the detail with a way back.
Every row is `ListRow.vue`, in the list and for the songs in a detail alike: the
cover, which plays it and shows the headphones while the row is pointed at
(always on touch), then the name with the
artist beside it in the same size (`NameAndArtist.vue`, also the heading of a
detail), a line of
details and a line for what is special about it, and a tick at the end where an
entry can be left out. It has no arrow and no buttons: a click shows the
detail, and what can be done is there. One nothing is done to is `muted`, but
not its tick and what the row says about it. Deciding about one goes on to the next
undecided one. Arrow keys go through the list, space plays; what a detail has to
load waits until an entry is settled on (`settled.ts`). Sorting an artist's songs
(`views/SortArtistView.vue`), the matches of many albums, the import, the
history, missing songs, the trash and songs assigned one by one
(`views/TagSongsView.vue`) are built this way. `EntryList.vue` keeps
track of the current entry: once it has left the list, the one that took its
place. An entry made of others, such as many albums tagged at once in the
history, lists them in its detail; one of them takes the place of that detail,
with a way back to it.
Two or three ways to do a thing that need explaining are cards beside each other,
each with what it does and when it is the right one (`SortHow.vue`), instead of a
segmented control. What a run changes in numbers is before and after in large
figures, with the names behind them (`SortAlbumSum.vue`). Songs that move
are one list, each with the album it leaves and what becomes of that
(`SortOriginLine.vue`); an album several of them leave says it once, as a heading
above them.
Sorting many artists (`views/SortArtistsView.vue`) is picked from an
`AlbumWorklist.vue`. In the result the rows are the artists, and the detail has
all albums of one below each other (`SortArtistDetail.vue`): mostly it is one
album, not worth another level.
The tool is part of the address (`/tools/missing`), every tool stays mounted, and a tab carries a count of
what waits on its tool, so there is a reason to open it without opening it
first.

Tags & files, the first tab, is an overview instead
(`components/tools/TagOverviewSection.vue`). On top are the steps for tidying
up a collection (`TidySteps.vue`), one line each in the order that makes the
next one easier: number or tick, name, how far it is. One is open
(`TidyStepBody.vue`), the next that waits for somebody or the one running, with
the same three numbers in every step (put right, already fine, needs you), up to
three of its findings, and its buttons. Only the next step's main button is
filled, and a button says what it does, with the number or the value ("Look at
38 new names", never "Continue"). A finding has the clear fix right on it and
"Leave as is"; what takes more than a click leads to its page. Findings are
`TidyFind.vue`: a `ListRow.vue` with its buttons beside it, below the name where
it is narrow, and no detail, as there are three at most. Done, skipped
and left count as settled. Once all are, the steps are one line, which also says
what came since, and they can be put away for the account.
Below are the albums as covers, each a link to the page it is put right on, with
chips that carry a count over them - first all albums and all incomplete ones,
then after a hairline each thing that can be lacking. Between them a chip with
an arrow leads to the songs that sound like another one: a link, not a filter.
Beside them is the history by day, on a wide page with almost half of it: there
its detail is beside its list. A tool with something to work through starts
from what is there to do, in pictures, not from a column of buttons.

Many songs to decide on (`views/TagSongsView.vue`) are a list with the choice
beside it, in groups picked with counting chips; settling one goes on to the
next. What to choose from are rows too (`ListRow.vue` with `pickable`): a click
anywhere picks one, which gets a filled tick in place of the circle, and what
tells them apart is on the right (`SongChoices.vue`, `SongThere.vue`,
`SongOptionCard.vue`). Only its cover and a button of its own do something else.
An album's track list is no such list but a small table (`TrackRows.vue`), and
only what is in doubt is asked: a song that is clear is a line, not a choice. The
exceptions are one menu below, "None of these", in whole sentences that say what
happens, and only those that apply (`SongAssignDetail.vue`). The songs that sound like another one are such a list, under the check
that finds them and one bar for the whole library. What a song's tags say is
struck through, with what it sounds like below. What is chosen carries a check,
in the list too, and says that it is written on saving. Of several files of a song
the one to stay is clicked, which goes on to the next song; each then says what
becomes of it, and saving does both (`SongThere.vue`). No button there acts on
"this file": next to a chosen one it is not clear which is meant.

Import (`components/tools/ImportSection.vue`) is there only where there is an
import folder. It shows one group at a time, by what there is to do about its
albums, picked with chips that carry a count: a first import can be thousands
of albums, and five lists below each other were too much to start with. Each
group has one filled button that acts on all of it or on what is ticked, and
says how many that is. A row says in a few words what sets the album apart
("8 new, 4 already there"); beside the list are the reasons one by one, the
tracks of the album it joins, and the way to its page. On that page a
song the library has says so in its row, and beside the list how the two files
compare, with a tick to replace the old one; what Beacon suggests is in `primary`, never ticked by
itself.

A list for acting on many albums is `components/tools/AlbumWorklist.vue` with
`ListRow.vue`, for the import and for what a search at MusicBrainz found alike
(`views/TagBulkView.vue`): groups as chips, one filled button that names its
count, ticks, search, a virtual list on the page's own scroll, the detail beside it. A choice that sorts the albums into other
groups sits beside the chips. Doubtful ones are never part of "all". On the
overview's covers the ticks show on hover, on focus and once one is set, and
always on touch.

The page an album's tags are edited on (`components/tagging/TagBench.vue`, for
an album of the library and for one in the import folder alike) is a
workbench. The editions stay on the left, as cards of one height with the cover
filling it; what does not fit on a line is cut and said on hover. On the right
comes first whether it is the album at all, in a sentence and in numbers; what
would change is folded to a line that names what is replaced before what is
added, below the choice to only fill in what is missing. Then come the edition's songs disc by disc, as
a list with one of them beside it (`TagCompare.vue`, `EntryList.vue`): a row says
which track a file was taken for and whether it is that song, a missing one is
muted and has nothing to play, and files without a track are groups of their own
below. The detail (`TagCompareDetail.vue`) has the file and the track beside each
other, another track for it, what it sounds like, what is written into it, and
the ways to clear or delete it. What was typed by hand is looked over in the same
kind of list (`TagReview.vue`). The artist stands in a row only where it is not
the album's (`ownArtist`).
An edition that adds nothing says what the album still lacks, and the button that
saves is "Leave as is" then.
A page opened from the tools has its way back at the left of that bar, always
called "Back" (`PageFoot.vue`): not above the title, and not a second one beside
the other buttons.
Where it is narrow the editions are a strip above. Each side scrolls on
its own, and there is one bar of buttons at the foot that stays in reach. The new
cover lights the top of the page, blurred and faint enough for text to stay on
the theme's colours. Old against new looks the same everywhere (`TagChange.vue`):
only the words that differ are marked, new ones in `success`, old ones struck
through and muted. Files that move are two folder trees by the same rule
(`PathTrees.vue`), old beside new, below each other where it is narrow.

## Surfaces

```html
<div class="beacon-panel">…</div>
<!-- padded -->
<dl class="beacon-panel beacon-panel--flush">…</dl>
<!-- rows bring their own padding -->
```

`.beacon-panel` is 18px/20px of padding, a 14px radius, a `--beacon-hairline`
border and a 2% white fill. A panel reads as a slightly raised area of the
same surface, not as a second colour. `--flush` drops the padding and clips
the corners, for a list of rows whose separators have to run edge to edge.

Radius ladder, so a sheet reads as the container of its parts:

| Radius | Where                                                     |
| ------ | --------------------------------------------------------- |
| 16px   | a dialog card                                             |
| 14px   | a panel (12px on a phone, where padding tightens to 14px) |
| 12px   | a tile, a station card, a segmented control               |
| 8px    | a small element _inside_ a surface                        |
| 4px    | cover art and any other image, everywhere in the app      |
| 0      | mobile list rows - a stack of rounded cards is not a list |

The 8px step is the one that keeps getting invented on the spot - it had
been written as 6, 7, 8 and 10 in different files. It is for the parts a
surface is made of rather than for a surface: a toast's icon badge and its
close button, a `kbd`, the caption pill over the lightbox, a row inside a
panel. Anything that is itself a surface takes one of the steps above it.

## Dividers

One rule: `1px solid var(--beacon-hairline)`, drawn **between siblings only**,
never after the last one - there it underlines the end of a list instead of
separating anything.

```css
.setting + .setting {
  margin-top: 18px;
  padding-top: 18px;
  border-top: 1px solid var(--beacon-hairline);
}
```

In a two-column grid there is no `+` to use, since each row is two cells:
draw the border on both cells and clear it on the first row
(`> :nth-child(-n + 2)`). See `InfoRows.vue`.

Resist a second, quieter divider colour for "there are a lot of these" - it
was tried in the track-info dialog and only made that dialog the one place
with two kinds of hairline.

## Context menus

Every right-click menu is cut into the same four sections, in this order,
each introduced by a `<context-menu-section>` heading. A menu simply leaves
out the sections it has nothing for - it never reorders them.

The heading is `.eyebrow-label` + `.panel-title`, the same pair a section
inside a panel wears, so it brings its own hairline and there is no
`<v-divider />` beside it: titling a section costs the menu no height it was
not already spending on a separator.

| Section    | What belongs in it                              | Entries today                                                                        |
| ---------- | ----------------------------------------------- | ------------------------------------------------------------------------------------ |
| Playback   | What comes out of the speakers, and when        | Play / Play all, Play next, Mix in, Add to queue, Preview, Song Radio / Artist Radio |
| Library    | What is still true tomorrow                     | Add to playlist, Rename, Delete, Add to library, Download, Copy path                 |
| Navigation | Somewhere else in the app                       | Go to album, Go to artist                                                            |
| Dialogs    | Opens something over the page instead of acting | Show image, Info                                                                     |

Within Playback the order is when it plays: now, next, at the end - and then
the Radio entry, which is the one that conjures a queue rather than adding to
the one there is.

A song already in the queue (the queue drawer's menu) is moved rather than
added, so its Playback section reads Play, Play next, Move to end, Remove from
queue - the same order, with removing as the last thing before the Radio
entry.

The split that keeps getting redrawn by hand is Add to queue vs. Add to
playlist. They sound alike and belong in different sections: the queue is
undone by playing something else, a playlist is not.

The tools' rows have these menus too. A song still in the import folder is in
no library, so its menu is short: Preview, Copy path, Go to album. A right-click
into a text field keeps the browser's own menu, for pasting.

Two actions fetch files and must not look alike. "Add to library"
(`mdi-import`) brings an added server's music into Beacon's own library;
"Download to this device" (`mdi-download`) is the browser's download, and the
only one with that word and arrow.

A menu that a control opens is not a context menu, even with the same
section heading inside: it drops from the control (`v-menu` with an
activator, as `LibraryFilterMenu.vue` and `LibraryFolderMenu.vue` do), not
from the pointer. Opened where the pointer happened to be, the sidebar's
library picker read as a right-click menu. In the nav rail such a control
is a filled field with the select's up-and-down mark at its end, so it does
not pass for one more place to go.

In the library picker a media server is known by its logo
(`components/auth/serverIcon.ts`): before its name in the section heading, or
on the entry itself when the server has a single library. The logo is grey
while nothing of that server is shown. All names start in one line, ticks sit
at the end of the row, and the row is what is clicked. The button shows the
logo too when only one of several servers is picked - except Beacon's own
library, which is a music folder there: in the sidebar its lighthouse would
stand right below the app's.

## The artwork backdrop

Beacon's one hero effect: the artwork of whatever the surface is about,
blurred past recognition behind it. Same recipe everywhere (HeroBand,
DetailHeader, NowPlayingView, SongInfoDialog):

```css
inset: -20px; /* real image at the edges */
filter: blur(38px) saturate(1.4) brightness(0.55);
transform: scale(1.15);
```

over a two-stop scrim that keeps text readable and lands the amber on the
far side:

```css
linear-gradient(120deg, rgba(18,20,28,.94), rgba(18,20,28,.74) 48%, rgba(245,169,78,.18)),
linear-gradient(to bottom, transparent 55%, rgba(18,20,28,.55))
```

Ask the server for the cover at **300px** (`client().coverArtUrl(id, 300)`):
it is about to be blurred, and every other backdrop in the app asks for that
size, so it stays one cached image rather than a private resolution per
caller.

One surface deliberately breaks the blur, for a Fanart.tv image that is
already a large, wide photo: a detail page's backdrop
(`DetailPageBackdrop.vue`'s `.detail-page__backdrop--photo`), shown sharp
with a scrim over its top and masked out towards the bottom so the content
below sits on the plain surface. It takes a 16:9 area at the band's height
rather than spanning the page, so a band wider than 16:9 does not crop the
photo's top and bottom; a taller band shows a larger photo. Behind the
header's text it stays opaque and is shaded instead - the same black,
eased shade as `DetailHeader`'s banners, up to just past where the text
ends. It keeps to the right edge, and its left edge is continued to its
left (`services/edgeFill.ts`), as a banner's is - only the left edge,
since the rest of the photo's border is nowhere near it. The continuation
is drawn from the photo's background where it has one, so a sleeve or a
sign reaching the edge is left out, and its own bands carry for 15% of the
photo's width before easing into that background (or else the edge's main
colour, not an average: a blue backdrop with white lettering stays blue).
Settled into one colour, any edge reads as part of the picture, so no edge
is judged too busy to continue. Only a photo whose pixels can't be read
fades out to the left onto the surface instead; that fade is eased, since
a linear ramp shows a seam
where it starts. On a phone, where the text runs the full width anyway,
there is no shade and it is the full band again.

The album page uses the `banded` arrangement: a header of 40% of the window
that stays in view, with the backdrop spanning exactly that header and
eased out to nothing by its edge (its photo at 2.4:1 rather than 16:9,
since a header that shallow would otherwise be half empty), and the track
list scrolling on its own below it. Its `DetailHero` is the `large`
variant - a cover as tall as the header, the name beside it at display size
and wrapping (up to three lines) before it reaches the photo. Over the name
sits the release type ("Single", "Album · Compilation") rather than a plain
"Album"; under the meta line, label, edition and reissue year as small
tonal chips, then the album's Wikipedia paragraph (three lines before "Show
more"), then Play, Shuffle and Preview (`PreviewButton.vue`, tonal like
Shuffle; a playlist page has Play and Preview), then "Missing songs",
the download and last "Edit tags", tonal too; on a narrow window they wrap.
What works on the album is a pill down here; the controls at the top right
are for the favourite, the rating and the background. The header's height is a minimum, so an
expanded paragraph grows it rather than spilling out.

The missing songs it shows (`MissingSongRow.vue`) sit in the track list at
their place on the album, in the same columns, dimmed to 55% and back to
full on hover or while their preview plays - the dimming is what says they
are missing, no label. The songs the library holds take the edition's
numbering meanwhile, so the numbers run through. The actions cell holds
only the "..." menu (also on right-click): the preview, and "Artist - Title"
to copy - there is nothing to star, rate or queue. A double-click previews.
Under a column sort they are sorted in with the rest.

Both are preloaded (`services/preloadImage.ts`) before the layer swaps: a
background-image set and activated in the same tick is blank until the bytes
land, so the crossfade would end on a pop instead of an image.

The artist page's header is `DetailHero.vue`, shared with the album page,
rather than `DetailHeader.vue`: an artist is the one subject with a
Wikipedia paragraph and a Fanart.tv clear logo (which stands in for the
plain-text name, kept for screen readers), both of which it renders through
its `#description`/`logoUrl` when a page supplies them. Its bio slot
reserves its height whenever a page passes it, so the artist page never
shifts under the reader when Wikipedia answers; the album page passes no
bio slot and gets no reserved gap. The paragraph sits directly on the sharp
photo, past where the scrim has faded out, so it carries a soft drop-shadow
to stay readable there (`ArtistBio.vue`).

The list pages' headers (Artists, Albums, Songs, Playlists, Radio,
Favorites, a genre) have no picture of their own, so they show no artwork
square at all - a square holding only a generic icon took room from the
title without saying anything. Their text centres vertically in the card
instead, and the title is larger than elsewhere, `clamp(2.75rem, 3.2vw,
3.5rem)` - up to the album page's name. With Fanart.tv on, `DetailHeader`'s
`storedFanart` cycles them through the artist banners connect has already
downloaded - a genre's through its own artists' only - every 12 seconds;
until connect has any banners, through the backgrounds. The Home page's
hero card shows the playing artist's banner and nothing else - without one
it keeps the blurred cover; the background photo is the artist page's and
Now Playing's. A
Fanart.tv picture on either card is never cropped at the top or bottom: it
is the card's full height at its own shape (a banner's 5.4:1, a
background's 16:9). Where the card is wider, the free width is shared
equally either side of it - centring it, but never left of where the text
ends - and filled with the picture's own
edge colours (`services/edgeFill.ts`), which its ends soften into - opaque out to the edges, behind the text
too. As on the detail pages, each edge's own bands carry for 15% of the
picture's width and then settle into one colour, the background or else
the edge's main colour, so whatever reaches an edge only shows beside it. Only the scrim darkens it there, from the left edge to just past where
the text ends (measured, `services/textExtent.ts`), so where there is room
the darkening falls on that edge colour and the picture itself stays
untouched. A banner wider than the card is held to the right edge and loses
its left end instead. Either way over a scrim without the amber wash, which would read
as a colour cast on a photo. Now Playing drops its colour wash over the artist's photo for
the same reason. No new image is fetched for any of it; a hidden tab and
reduced motion hold the cycling still.

The login page (`LoginBackdrop.vue`) shows backgrounds sharp and across the
whole window, cycling like the list pages' headers, under an even veil in the
theme's background colour (45% at the top, 85% at the bottom). The card on top is the chrome's tone at 65%, without blur, so that a face behind it still shows; its server tiles and fields stay opaque. The artist's logo sits in the bottom right corner, where there is room beside the card. Its amber glow
only shows while there is no photo.

Where the backdrop can _change_ while the surface stays (navigating from one
album to the next, the next track starting), it needs two stacked layers and
`services/crossfadeBackdrop.ts` - `background-image` cannot transition. A
dialog that is built fresh each time it opens does not need this. The fade is
0.6s everywhere.

## Lists

Phone list rows are one primitive, `.mobile-row` in `base.css`: 60px tall,
48px of artwork (`MOBILE_ROW_ART_SIZE`, kept equal to the CSS), two lines of
text, a hairline under every row but the last, no radius. Queue, Library,
Playlists and Radio all use it - what a row _carries_ differs, how tall it is
does not.

Desktop rows get their hover from `--beacon-hover`; a plain `v-list` opts in
with `.beacon-list` on its container.

Radio and Playlists in their list forms are large rows in
one `.beacon-panel--flush` rather than tiles (`RadioStationCard.vue` and
`PlaylistCard.vue` with `row`, placeholders from `RowSkeleton.vue`): artwork
on the left, a name at 1.15rem/600 (Inter - the serif is never for a row), a
quiet meta line, one line saying what is in it (a playlist's main artists,
the last title heard on a station) and tonal genre chips; the actions sit as
plain buttons, not pills, centred on the right. No backdrop - a page of rows
each with its own moving picture is too much at once.

The Radio page's default form is a wall built like the Playlists one, one
sleeve per station rather than a stack: a station has one logo, so there is
nothing to flip through. The sleeve takes the logo's own background colour, so
a logo reads as a whole cover (`services/stationLogo.ts`); a logo without one
stands in front of a blurred copy of itself. A logo is
enlarged at most threefold, and sized by what it fills rather than its
transparent margin, so logos come out alike without a small favicon turning
to mush.
The station that is on is marked by its name and level bars, not a fill.

The Playlists page's default form is a wall of record stacks
(`PlaylistCard.vue`, a grid of at least 220px columns): each front record is
as wide as its column, the name, length, two artists and genres under it.
The stack only flips through the playlist's own albums while the card is
pointed at. Play and Preview appear on the front record then, as round
buttons, and the record in front casts its colour on the page around it,
following each flip. That glow is for the one card being pointed at, so it
never amounts to a page of moving pictures.

Its sections say who sees a playlist: "My playlists" are the user's own and
private, "Shared by me" their own and public, "Shared with me" everyone
else's. Each playlist is in exactly one (`services/library/playlistBrowse.ts`).

Albums, Artists and Playlists switch between their grid and a list (a `v-btn-toggle`
with `.beacon-view-toggle` in the filter row - the field's 40px pill, the
shown layout in amber - remembered per page). A list line is the card itself in
its `row` form (`AlbumCard`/`ArtistCard` with `row`), 56px tall, figures in
fixed right-aligned columns - one component, so the two layouts share the
context menu and the heart instead of keeping two copies in step.
Where the server has a 1-5 scale, the line also carries its stars before the
heart, like the song table's rating column: shown once set or on hover, and
the first thing to go when the list is narrower than 640px.

Home uses a third form of the same cards. Its recently played albums are
`AlbumCard` with `tile`: 72px tall, a 56px cover beside the name and artist,
on a panel's 2% fill at the tile radius, two rows of as many as fit across.
The whole tile plays; the name still opens the album. Its most played songs
are `SongCard` with `row` - the album row's geometry with a rank in front and
the play count behind - five to a column, two columns once the section is
760px wide, a third from 1500px and a fourth from 2600px (an ultrawide;
a 2560px monitor stays at three), where fewer only stretched each line.
Ranked down the first column and on into the next. A song table there
brought column headings and sorting to a list that is only ever read.

The phone's Home (`MobileHomeView.vue`) shows the same shelves, from the
same code (`composables/homeShelves.ts`), laid out for one hand: a compact
hero with the cover beside the text, the recently played as two columns of
`MobileAlbumTile` tiles, songs as `.mobile-row` lists of five, and albums to
browse as sideways rows (`v-slide-group`). A tile's cover carries a play
mark and plays; its name opens the album. Home is for starting something,
so playing is the bigger target - the library's rows, which are for
picking, open on a tap instead. The desktop's "new artists" shelf is left
out: those artists are not in the library, and every way to them leads out
of the app.

A tile that is a link does not lift or move on hover; only what is inside
it may answer the pointer (the Genres page's crates flip through their
records). Tiles that rose on hover flickered under a pointer swept across a
grid of them, each one jumping as it was entered and left.

`.mobile-row__text` clips both of its lines itself - a row is a fixed 60px,
so a long title has nowhere to wrap to. No list component says
`text-truncate` on its own lines.

In a sorted library list the second line carries what the order goes by
(a year, the plays, the date added) at its far end: `.mobile-split-line`
puts the line's own text left and the value right, and clips only the
text. The grid cards do the same on their second line.

Two more shared classes serve the library pages, for the same reason
`.beacon-panel` does - they had been copied into six views each:

| Class             | What it is                                                     |
| ----------------- | -------------------------------------------------------------- |
| `.library-search` | The search box above a grid: 320px wide, with the gap under it |
| `.view-notice`    | The error banner or spinner shown in place of that grid        |

An overview page's header band (`DetailHeader.vue` without a cover) grows
with the window's width - `clamp(180px, 11cqi, 280px)` - rather than with its
text. The text needs no more than the floor; the banner beside it is sized to
the band's height, so on an ultrawide a fixed height left it a strip in the
middle of an empty band. Under the band, the filter row's fields carry
`hide-details`, so nothing but the sticky row's own padding separates the
band from the list.

Everything in a filter row is a flat 40px pill on one surface
(`.library-filter .v-field` in `base.css`): the field (`rounded="pill"`,
`flat`, its name as a placeholder rather than a label that would float up
inside the pill), a sort select, the view toggle. Exact spelling is an "Aa"
toggle in the field's end (`<exact-match-switch />` in `#append-inner`),
amber when on like a selected toggle segment - it belongs to the search, so
it does not stand beside it as a labelled switch. The phone library's
favourites filter is the same kind of toggle: a heart in the search field's
end, which narrows the list showing to the favourites and renames the page
"Favorites" while it is on, so a shorter list never reads as missing music. The top bar's search
carries the same toggle; the results page has none of its own and searches
again when the setting changes.

The library lists (Songs, Albums, Artists, a genre's page, a playlist's page) put their
controls in the same row: the search on the left, then, pushed to the right,
the grid/list toggle where there is one, a "Filter" pill and the sort select
at the end (`LibraryFilterMenu.vue`, `LibrarySortSelect.vue`), grouped in
`.library-controls` so they wrap as one, the sort select as wide as its
longest order and the only one of them that gives when space runs out. The filter is
one button with a menu, a submenu per field and checkboxes inside, not a
pill per field - the fields do not fit in a row, and the menu says under
each field what is picked. The button turns amber with a count while
anything is filtered. The sort select carries its direction as an arrow in
its end, and column headings are labels, not buttons: one place to change
the order, not two to keep in step. The album and artist lists label their
columns in the list form too (`LibraryListHeader.vue`, on the rows' own
grid; both lists take their columns from `services/library/listColumns.ts`,
the user's choice in `stores/libraryColumns.ts`, picked from the header like
the song table's, and narrowed to what fits the list's width), the sorted column lit in amber with its arrow. Where the order has
sections (letters, decades, stars, and the filter's ranges), the list draws
them as `.letter-divider` headings and the index bar lists the same
sections in short form.

The phone's Library (`MobileLibraryView.vue`) is browsed with the same
controls in one row under the Songs/Albums/Artists switch, but has no search
of its own - the top bar's search is the one place to search on a phone. A
heart pill at the start of the row stands in for it as the way to the
favourites. The filter is the icon alone there, its count a badge on it, so
the sort select gets the room. The grid uses `MobileGridTile.vue`, the
desktop cards' rules at a phone's column width (at least 140px, two columns
at the least), and the dividers are the same `.letter-divider`.

The desktop's index bar is no target for a thumb - 10px letters in a 20px
column, always on screen. The phone has `MobileSectionScrubber.vue` instead:
nothing until the list scrolls, then a 48px grip at the right edge, riding
at the scroll position and showing the section on screen. Dragging it opens
a rail of the sections between the sticky controls and the bars and jumps
section by section, with the section in a large amber bubble left of the
thumb (the thumb covers the rail itself) and, on Android, a short vibration
per section. A tap opens the rail to pick from instead. The list keeps its
full width, since the grip only lies over it while it is in use.

A playlist's page starts in the playlist's own order, offered first in the
sort select and not remembered between playlists. Dragging a row needs the
whole list in that order, so a search, a filter or another order turns it off.

Scrollbars are hidden app-wide (`base.css`) - scrolling still works, only the
chrome is gone. A scroll region therefore has to look scrollable on its own.

## Rows that are sliders

A speaker's volume is not a second line under its name: the row itself is the
slider (`VolumeFader.vue`). The level fills the row from the left in a faint
amber gradient, its edge a lit 2px line like a meter's needle; dragging across
the row, the arrow keys or the wheel set it. A finger only takes the row once
it moves sideways, so a vertical swipe still scrolls the list. The master over
several speakers is the same row one size up, and shows the spread
(`20–45%`) in its value. A row that only
names a speaker (in "same level" mode, where the master is the only level)
drops the fill altogether rather than showing it disabled.

The cast menu on the desktop is built from these: two halves, what is playing
on the left and what could be added on the right, so its height follows the
speakers in use rather than every one the network has. Below 620px it stacks.

On a phone (`MobileDevicePicker.vue`, and Remote Control's `devices.js`) the
same two halves sit in one column of a sheet: a grabber and a large title on
top, with round icon buttons for rescan and close, and the sheet closes when
pulled down by its top. The rows are a thumb's height, 56px, and the master is
68px, the one large thing in the sheet. The speakers to add sit in one grouped
panel per kind, each marked by its icon in a small tile, with a round `+`.
Every tap applies straight away, so there is no "Done".

## Empty states

A page with nothing to show uses `EmptyState.vue` (Vuetify's
`v-empty-state`): a quiet icon in a ring, a title saying what is missing,
and, where the app can say it, one line on how to fill it ("Tap the heart on
a song..."). Not a tonal `v-alert`: an info alert reads as a notice _about_
something, and an empty list is not news. Alerts stay for what is one: an
error, a warning, a notice inside a dialog.

## The top bar

The desktop app bar holds one thing: the search, an always-open pill in the
middle of the window, reachable with Ctrl+K (Cmd+K). The history arrows sit
to its left in Electron only. The Beacon mark heads the nav rail at the bar's
height, so the two read as one strip, and the rail's collapse toggle sits at
the bottom with Settings - chrome, not a destination.

At its right end an icon appears while Beacon's own library is working on
something, or when something ended that nobody has ticked off yet
(`components/tasks/`). It is there for administrators only and goes away by
itself: nothing else moves in beside it. Its badge gives the number, amber as
everywhere and red once something failed; what got through is in the list
without counting. The list behind it is a menu, a row
per job: what it is, what it is about and how far, the thin bar of
`ToolProgress.vue`, and stopping as an icon.

## Overriding a child component's own styles

A class you put on a child component lands on that component's **root
element**, alongside its own classes - and scoped CSS adds one attribute
selector to each side, so `.my-class[data-v-parent]` and
`.child-class[data-v-child]` tie on specificity. Which one wins is then
decided by stylesheet order, which is not something to build on.

Name both classes:

```css
.artwork-lightbox__art.cover-art {
  background: transparent;
}
```

`:deep()` does not help here - it targets descendants, and the root element
is not one. The same pattern is in `NowPlayingView.vue`
(`.radio-cover-art--transparent.cover-art`).

The recurring case is `CoverArt.vue`'s faint placeholder fill, which is
right in a grid (a cover reads as a tile before it arrives) and wrong
wherever the picture is `contain`ed inside a square box: what is left over
then shows as grey bars beside a portrait photo or above a wide logo.

## Chips

A chip is for a **tag** - one of a set the reader scans rather than reads:
the genres and moods on a track, the "can be switched off" marker in the
privacy sheet. `size="small" variant="tonal" color="primary"`, laid out in a
wrapping flex row with a 6px gap.

Not for a value that happens to be short. A bitrate, a format or a year is
one fact and stays plain text - chipping those turns a spec sheet into
confetti. A list of identifiers (ISRC) stays text too: it is there to be
copied, not scanned.

Every field that is typed or picked in is `variant="solo-filled"`: text
fields, selects, comboboxes, text areas. `outlined` is for `v-btn-toggle`,
not for fields. A bare `<input>`, where a list has too many rows for a
Vuetify field in each (`TagSongRow.vue`), takes the same filled look.

Where a view can be edited, its own rows turn into fields: same place, same
order, same text size, and what cannot be edited stays. A song's info dialog
does this (`InfoRows.vue`, `TagField.vue` with `in-row`). A changed field has
a `primary` edge on its left and the old value below it.

What a multiple `v-select` has picked is chips (`chips`, `closable-chips`
or a `#chip` slot with the same look), whatever the values are - the lyrics
providers, the accounts in the casting permissions, the formats per
speaker. There they are a set to scan and take things out of, not a spec
sheet. One that cannot be taken out carries `mdi-lock-outline` instead of
the close button, at full colour rather than disabled grey: it is chosen,
just not removable.

## Switches

A `v-switch` is never `inset`: the app's switches are the plain track and
thumb, the same in settings and on the tools page.

## A choice of a few

`SegmentedControl.vue`, for two to four options with short names, with an
`icon` each where that helps telling them apart. What an option does is shown
once below it, for the one chosen, rather than under every option: the file
paths (`LibraryPathSetting.vue`) show a few songs in the folders the
chosen pattern makes. The songs are fixed ones that tell the options apart;
what a library happens to hold seldom does.

## Advice on a setting

A setting says what it is in its label, and what it does in the `.setting__hint`
line under it. Neither of those is the place for _which value to pick_ - that
is a paragraph, it is only wanted once, and permanently parked under the
control it pushes the rest of the page down for everyone who has already
chosen.

So recommendations go behind an info button beside the label
(`components/settings/QualityTips.vue` is the one that exists), in a
`v-tooltip` with `open-on-click` on top of the default hover - half of this
app runs on a phone, where there is no hover to open anything with. The
activator is a real `v-btn`, not a bare `v-icon`: it has to be reachable
with a keyboard and carry a name a screen reader can read. The `title`
attribute is not the cheap version of this - it never appears on touch, and
it collapses several lines into one.

The lines themselves are written per setting rather than shared, because two
settings that look alike rarely answer the same question: the audio quality
for this device is about how much data to pull over the connection it
happens to be on, while a cast device sits on the same network as connect
and is weighing compatibility instead.

## Where a setting holds

A section whose settings do not simply belong to the account says so with
icons at the end of its heading, `components/settings/SettingScopes.vue` in
a `.section-head` row: this device only (`scope: 'device'`), all accounts
(`scope: 'everyone'`, what an administrator sets, a shield; `'server'` for what
reaches the media server's other accounts, a scan), synced with the paired
Beacon server (`shared: '<account setting>'`, or `synced` for something with
its own record of that), and lent by that server and changed there (`lent`).
A setting of the account carries nothing: that is most of them, and marking
the rule would only be noise.

Only icons, so a heading stays a heading; what each one means is its
tooltip and its accessible name, with `open-on-click` for a phone, the way
the info buttons do it. While every setting of a section holds alike, the
icon sits at the end of the section heading, once, and not at the settings
too. Where they differ (Playback, Online services), the section heading
carries none, and each setting carries its own at the end of its own heading
(`part` with the setting's `id`): the label row, or for a field, a select or a
switch that is its own heading, the row of the control
(`.setting__scoped-row`). The list given is what is on show for this account:
a setting that is hidden must not keep the section from its mark, and one that
is there must not be left out, an administrator's key among them. The marks sit outside the `h2`, so the heading's name is the
title alone.

`everyone` is the installation's, so on the desktop app, whose backend
serves nobody else, it reads as this device, unless the value comes from
the paired server. Whether a pairing shares a setting comes from the
server-link status (`shared_settings`, connect's `LINKED_FIELDS`), not from a
list kept here. A hint does not repeat what a mark says.

## Dialogs

### How big

Width, by what the dialog is for:

| `max-width` | For                                                      |
| ----------- | -------------------------------------------------------- |
| 400-420     | a form or a confirmation - a rename, a delete, a pairing |
| 460-480     | a form that opens with `ChoiceTiles` - a playlist, a key |
| 560-720     | something to read - shortcuts, privacy, a track's fields |
| 820-920     | a list or a long document - Discover, release notes      |
| 1080-1100   | the help with its contents column, albums side by side   |

Height is **one value, not a judgement call**: a dialog whose content can be
arbitrarily long wears `.beacon-dialog`, which caps it at
`--beacon-dialog-max-height` (70vh) and scrolls the body inside that cap.

```html
<v-card class="beacon-dialog">…</v-card>
```

Why capped at all: Vuetify lets a card grow to roughly 90% of the viewport,
at which point the app behind it is a sliver at the top and bottom and the
dialog reads as a takeover of the page. At 70vh the app bar and the player
bar stay in view, so it reads as something opened _in_ Beacon. Four dialogs
had each picked their own answer to this (68, 70, 70 and 76vh, and one with
no cap at all), which is exactly the drift the class exists to stop.

Two things the class deliberately does **not** apply to:

- **Small dialogs** - a rename form, a confirmation. Their content is a fixed
  few lines; a cap there only invents a scroll region nobody needs.
- **A fullscreen phone dialog** (`:fullscreen="compact"`), where the dialog
  _is_ the page. `RadioDiscoverDialog.vue` shows the shape: the shared class
  on the windowed branch, `--beacon-chrome` on the phone one.

`ArtworkLightbox.vue`'s `72vh` is not a dialog cap and must not be folded in

- it is the size of the _picture_, sharing the window with a caption beneath
  it. The phone's bottom sheets (50-60vh) are their own family too.

### The cap has to scroll, not clip

`max-height` alone is a bug: measured in a real browser, v-dialog's own
`scrollable` left `.v-card-text` at `overflow-y: visible`, so the card
clipped at the cap and everything past it was unreachable. The privacy sheet
shipped that way once. `.beacon-dialog` carries the flex column and the
`overflow-y: auto` that actually make it scroll, and
`PrivacyDialog.layout.browser.test.ts` is the test that holds that down for
every dialog wearing the class - including the assertion that the _card_
does not scroll, which is what "the cap is clipping" looks like.

### The rest

- `scrollable` on the `v-dialog`, and never a second scroll region nested
  inside the body.
- Close: a text button ("Close", `common.close`) at the right of
  `v-card-actions`, after a `v-spacer`. Not an `mdi-close` icon at the top
  right instead - the one exception is a dialog with a picture-backed
  header, which uses the icon only, since the footer button would sit under
  a header that already offers one.
- Every button in `v-card-actions` is a text button. The one that confirms is in
  the accent colour (`color="primary"`), one that deletes in `error`, without a
  fill, a pill or an icon. A filled pill belongs on a page, or inside a dialog's
  body.
- A dialog that changes the picture behind it (the Milkdrop menu) sits at the
  right edge of that picture (beside an open queue, not under it) and
  without a scrim, so the change stays in view. Its button stays lit while
  it is open.
- A dialog's switches sit in a `.beacon-panel--flush`, one row each with the
  words on the left and the switch on the right, the whole row clickable
  (`DeviceKeyDialog.vue`). Help is the
  icon in the title row, so the footer is left to the buttons that end the
  dialog.
- An exception to "never a second scroll region": inside `.beacon-markdown`
  (below), a code block or a table scrolls sideways on its own. Neither can
  wrap, and on a phone one would otherwise widen the whole dialog.

### Rendered markdown

Our own markdown files shown in the app - the release notes, the bundled
docs in the help dialog - go into a `.beacon-markdown` element:

```html
<div class="beacon-markdown" v-html="html" />
```

It carries headings, lists, links, inline code, code blocks, tables and
quotes, in `base.css` rather than as `:deep()` rules in each dialog, since
v-html content never gets a component's scope id. A dialog only adds what is
its own, like the release notes' pill-shaped section headings.

Code blocks in the help docs are highlighted when the fence names a language
(` ```python `). The colours are the theme's own - keywords in primary,
strings in success, numbers and built-ins in info, names in warning, comments
in a faded on-surface - so a self-made theme gets matching code without
anything extra. Only the languages the docs use are bundled
(`services/help/codeHighlight.ts`); a new one goes there first.

Headings between a `<!-- tabs -->` and a `<!-- /tabs -->` line in a bundled
doc are shown as tabs, one per heading of the level the first one has: for
alternatives of which a reader wants one, like one reverse proxy's setup out
of five. GitHub hides the two markers, so the doc reads the same there; the
tabs' look is in `base.css` with the rest of `.beacon-markdown`.

The help adds `.beacon-markdown--sections`: its main headings in the accent
and the text under them set in by 1rem, so a question stands out of its
answer on a page that is nothing but those.

A doc that wants a help entry somewhere in the app goes into `docs/help/`,
in the group it belongs to (`docs/README.md` says which is which), and is
opened with `emitter.emit('openHelp', id)` from where its question
comes up. The help dialog itself is the exception to `.beacon-dialog`'s cap:
it takes the same 70vh as a fixed height, since its contents column and the
page scroll side by side and a card that changed height with each page would
move the contents under the pointer.

## Options few people need

The login form's Advanced part (`.login-options` in `ServerLoginView.vue`) is an
accordion: one row per option, with an icon, its name and under that what it is
for. Once something is set, that line becomes the value in the accent colour, so
the closed row says everything. Fields and their explanation only show in the
open row, one at a time, and a failed login opens the row that can fix it.

## Editors that read as sentences

The smart playlist editor (`views/SmartPlaylistEditorView.vue`,
`components/smartPlaylist/`) is a form, and is built not to look like one:
each rule is a line of text - field, how, what - rather than three boxed
inputs.

- **The words are buttons without a face.** The field is its amber icon and
  its name at 600, the operator a quieter word after it; both are `<button>`s
  for the keyboard and open a menu, and only show a background when pointed
  at. A plain `<button>` brings the browser's grey face along, so
  `appearance: none; background: none; border: 0` comes first.
- **The value gets the control its kind deserves** - stars for a rating,
  yes/no for a flag, a number and a unit for a span of time - and only the
  value is a filled field.
- **Menus of many choices are grouped**, with the context menus' section
  heading (`ContextMenuSection`), not sorted alphabetically.
- **Two kinds of marked row.** A red border means "fix this before it can be
  saved"; an amber border with a faint amber fill means "this is why the
  result looks the way it does". The second is information, never an error.
- **A name that is edited in place** wears the title's own type
  (`.detail-title`) and shows it is a field only on hover and focus.
- **The dialogs for creating and editing a playlist have the same head**
  (`PlaylistDialogHead.vue`): its record sleeves beside the name, with a line
  under it because an empty field has nothing else to show it is one. The
  front sleeve lights up with a name, the moment it can be confirmed. No tinted
  wash behind it: the head is one flat surface. Private or public is two tiles
  saying who sees it (`PlaylistVisibility.vue`), not a switch; the chosen one
  is marked by its outline and icon, not a fill. `ChoiceTiles.vue` is that
  control for any choice between a few things that need a line of explanation,
  `stacked` where that is a sentence or two.
- What only holds for one long job is asked in the dialog that starts it
  (`TagSearchDialog.vue`), not set on the page beside its button.
- Signing in to a media server looks the same on the login page and in the
  dialog that adds another one: `components/auth/` has the tiles with the
  servers' logos (`ServerTypeTiles.vue`), the Quick Connect code with its copy
  button and the rows under Advanced (`ConnectionOptions.vue`).

## Debug overlays

What Now Playing shows at log level Debug - the visualizer's sync readout
and the cast stream per speaker - sits in `DebugPanel.vue`, with its readings
laid out by `DebugReadings.vue`. A new diagnostic goes into the same frame
rather than getting a look of its own.

- **Dark whatever the theme.** It floats over the artwork, never over the
  page, so it is the one place a literal near-black is right. The state
  colours inside it are still the theme's (`success`, `warning`, `error`).
- **English, not translated.** It is for whoever is chasing a fault, not
  for listeners.
- **Every panel can copy its reading** as one timestamped snapshot, and the
  legend, where there is one, starts folded away.

## Figures

A picture of how things are set up, in the help, is boxes and lines
(`components/figures/SetupFigure.vue`, the pictures themselves in
`helpFigures.ts`, placed with `<!-- figure name -->`). In English, like the
pages around it:

- Each side is a stack of rows whose lines run into a rail on the side
  facing the box. A short line joins the rail to the box at its middle, so
  the rail never runs along the box's edge; the box keeps its natural
  height. No arrowheads: the column heads say which way it goes. Without a
  right side the figure is a fan into the box.
- A media server is drawn with its logo (`FigureIcon.vue`, `logo:navidrome`,
  `logo:navidrome+jellyfin+plex` for "one of these"), the same marks as on
  the login page; everything else with a Material icon.
- The kind of access is an icon on the line, the same word in the box, and a
  legend of the kinds the figure uses. Sync is dashed.
- Flat fills, no gradients, and no motion: it is a diagram to read, not a
  state to watch.
- Under 560px of its own width it is one column: the box first, then each
  side as a list along a vertical line.
- Pointing at a row lights it and its line and dims the others.

Where there is no single box in the middle, such as friends sharing their
music between their servers, the picture is cards instead
(`FriendsFigure.vue`): one per household, what it shares and whose music
it plays, side by side and on a phone one below the other. Lines between
equals cross and do not fit a phone.

Who keeps what next to such a figure is `StaysWhere.vue`, two columns.

## Motion

Two speeds carry almost everything, and a new component should reach for one
of them before anything else:

| Duration | For                                                                 |
| -------- | ------------------------------------------------------------------- |
| 0.15s    | A hover, a colour, an opacity - feedback on something being touched |
| 0.6s     | The artwork backdrop crossfade (and the Stats chart bars filling)   |

0.15s is used about three dozen times and is the default answer. The rest of
what the app does is not drift - each of these is a different _kind_ of
movement, and they are listed here so the next one reuses a duration instead
of inventing a neighbouring one:

| Duration           | Where                                                                                | Why not 0.15s                                                                       |
| ------------------ | ------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------- |
| 0.1s               | Device rows in the cast pickers                                                      | A dense list; the standard speed reads as lag when the pointer crosses several rows |
| 0.3s in / 0.2s out | Toasts, queue rows entering and leaving, the phone library's section grip            | Something arriving should be noticed, something leaving should get out of the way   |
| 0.2s               | The login form swapping between server types                                         | A whole panel changing, not one control                                             |
| 0.25s              | Lyrics lines, a queue row being cleared                                              | Reads as the line changing rather than blinking                                     |
| 0.26s              | The login card's own height                                                          | Paired with the 0.2s form swap inside it                                            |
| 0.35s / 0.45s      | The lyrics column opening beside the artwork                                         | A layout change, and the artwork drifts sideways with it                            |
| 0.4s               | The visualizer row's height                                                          | Same: layout, not feedback                                                          |
| 0.5s               | A queue row landing after a drag                                                     | Confirms a drop the person made themselves                                          |
| 0.6s               | The waveform's bars changing shape for a new song, its playhead gliding after a jump | The bars filling, as on the Stats page; a jump that snaps reads as a glitch         |
| 0.7s               | Now Playing's flip card (artwork <-> lyrics)                                         | The one deliberate showpiece; it is meant to be watched                             |
| 0.9s               | The release-notes icon                                                               | A one-off flourish on a dialog seen once per version                                |
| 1.2s               | Now Playing's scrim and glow                                                         | Follows the colour extracted from the cover; a fast change reads as a flicker       |
| 1.1s / 1.3s        | The Stats hero: tonearm, count-up                                                    | The page's one entrance, once per visit                                             |
| 3.7s in all        | A Stats milestone moment                                                             | Rare by design (round numbers only) and closed by a click or Esc                    |

Loops are their own thing - they show a state rather than a change, so they
are slow enough not to nag: 1.8s for the page loader, 2.4s for radio's "on
air" pulse, 3.5s for the beacon on the sign-in screen.

**Every loop and every showpiece above answers `prefers-reduced-motion`**
with `animation: none` or `transition: none` - the page loader, the radio
pulse, the sign-in beacon, the flip card, the lyrics lines, the genre grid,
the search box, the visualizer, the waveform's song change and the Stats record and milestone moment. A new
one is expected to do the same.
