# Tags & files as five steps

Status: built 2026-12-26, not released yet (`library/internal/store/tidy.go`,
`library/internal/api/tidy.go`, `components/tools/TidySteps.vue`). Open: going
through the wording of the pages behind the steps, a review, and watching
somebody use it.

Whoever opens Tools > Tags & files should see at once what there is to do
about their collection, and where to start. All the functions exist
(`docs/plans/tagging.md`), but they are scattered: sorting an artist is only
found on the artist's page, renaming is a small card at the side, duplicates
are a tab of their own. The order that makes sense is only written down in the
help (`docs/help/faq/tagging.md`). This adds no way of tagging, only order.

## The steps

Each has one sentence, how far it is, and exactly one main button. The numbers
are examples.

1. **Recognise songs:** listens to every song, then "36 sound like another
   song". Leads to the sound check.
2. **Complete tags:** "212 albums incomplete". Starts the search, and leads to
   its results afterwards.
3. **Sort artists:** a new list to pick from, artists with the most scattered
   songs first, with a search field.
4. **Remove duplicates:** how many there are. Leads to the tab there is.
5. **Rename files:** "38 files do not match their tags". Opens the preview
   there is.

## Behaviour

- The next step that makes sense is open and stands out. What is done shrinks
  to one line with a tick.
- Matches that are waiting go first, and the closed step says so: a search can
  take a night, and its results were once not found the next day. Searching
  anew, which replaces them, is then the lesser button.
- Nothing is locked: steps can be skipped, and opened at any time. A skipped
  one counts as settled, so "All tidy" does not wait for it.
- What is running shows its progress in its step. Today's separate cards go.
- The wall of albums with its search and filters, and the history, stay below.
  The rename card at the side goes.
- The buttons on albums and artists stay, for "this one here bothers me", and
  so do all pages behind the steps.
- Still for administrators only, and not on the phone.

## What a step says

- **Three numbers, the same in every step:** put right, was fine already, needs
  you. "212 albums incomplete" alone says neither what has been achieved nor
  how large the rest is by comparison. A step is done when nothing needs you.
- **"Leave it as it is"** on every single finding. Some are meant to be that
  way (a live version, a song without a year), and without this a step would
  never be done. What was left is listed in its step and can be brought back.
  Kept in the library, for all administrators, and asked about again only when
  the file's tags change. **"Leave all as is"** does so with everything a step
  has found, after a question: for who wants a step ticked off without going
  through what is left.
- **Buttons say what they do**, with the value or the number: "Set the genre to
  Trance", "Look at 38 new names", not "Fix" or "Continue". Where the answer is
  clear it is right on the finding; everything else leads to its page.
- **Renaming is explained in its preview**, not in the step: examples, the
  pattern with a link to its setting, and why files stay where they are.
- **Names that cannot be mixed up:** complete tags, sort artists, remove
  duplicates, rename files. "Tidy up" is the whole of it and never a step.
- Nothing is written in the background. Every step shows first what it would do.

## Everyday use

The steps are for tidying up a collection. Most visits are not about that:
somebody has a new album and wants it in, or one album put right.

- **Importing never goes through the steps.** It stays a tab of its own, and
  tags, names and files an album in one go. Nothing has to be done before it or
  after it.
- **Once through, the steps are one line:** "All tidy", to be opened when
  wanted. The wall of albums is then at the top, with the search.
- **A few new songs do not bring the steps back.** The line says "3 new albums
  not checked yet", with one button for just those.
- **They can be put away** at any time, also with steps still open, for who
  tags elsewhere or likes the collection as it is. Kept with the account, and
  brought back from the same line.
- **One album is never more than two clicks away:** by the search here, or by
  the button on its page.

## How it is kept

- **The numbers:** `tidy_item` remembers everything a step ever found. What is
  no longer found was put right; what is left as it is has its own mark. The
  sound check and the duplicates keep their own marks for that
  (`sound_check`, `duplicate_apart`), so a group of duplicates brought back only
  shows up with the next search.
- **Put right** needs proof: a file counts once its name fits. One that cannot
  be renamed (a value missing, the name taken) is named as such, but the step
  counts as done, unless a value is missing: that can be added to the tags. A
  library out of reach does not either, and is looked at again after a minute.
- **A number is missed** only where somebody can put it right (2026-12-30): two
  files MusicBrainz has as one track of a release, by the same title, rightly
  share theirs, and what
  Picard files under "[standalone recordings]" has none. In a real library that
  left 9 albums of 235; whether a file is too many is for the other steps.
- **Heard** is a song only as long as the verdict is about its tags as they are:
  tagged anew it has to be listened to again.
- **Left for tags** holds until the album lacks something other than then.
- **Nothing more to find** (`searched`) is an album whose search found nobody to
  have the year, genre or cover it lacks. What nobody has is kept, not the album
  as such: once what was found is written it moves there by itself, and out of
  it when it lacks something else. A name, an artist or a number is for somebody
  to put right, so it stays open. A cover counts only once the archive, Deezer
  and the iTunes Store have all answered.
- **Scattered** is an artist on at least ten albums with only one song, those
  being at least half of their albums: 97 artists in a real library. Any other
  artist can be searched for in the step. Sorted counts once a run has written
  something, and until ten more such albums have come.
- **New** are albums that came after all steps were through and that a step has
  something to do for. Done by hand they are gone from the line. All is only
  through once it is known whether there is a way to listen.
- **Files to rename** are planned in the background, and again only when songs,
  tags, paths or the pattern changed. The step has nothing to leave as it is:
  the pattern decides, not the single file.
- **A song that sounds like another one** leads to its page rather than being
  written with a click: which of the two is right takes listening.
- **Skipping** goes for all administrators, putting the steps away for the
  account.
- The numbers take about 1.3 s for a real library: tags and sound 0.4 s each,
  settling sounds and artists 0.2 s each, duplicates and names below 0.1 s each.

## To do

- [ ] **Wording:** go through every tagging page with three questions: what do I
  see, what am I to do, what happens when I click? A list first, changes after.
- [ ] **At the end:** a review, then watch somebody use it who does not know
  Beacon.

## Decided

- Sorting artists is part of the way, marked as optional, as many want to keep
  their compilations.
- Import and Loudness & tempo stay tabs of their own: both are another matter.
