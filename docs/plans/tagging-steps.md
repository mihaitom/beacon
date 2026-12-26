# Tags & files as five steps

Status: planned 2026-12-26, nothing built. A preview comes first.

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
4. **Tidy up duplicates:** how many there are. Leads to the tab there is.
5. **Rename files:** "38 files do not match their tags". Opens the preview
   there is.

## Behaviour

- The next step that makes sense is open and stands out. What is done shrinks
  to one line with a tick.
- Nothing is locked: steps can be skipped, and opened at any time.
- What is running shows its progress in its step. Today's separate cards go.
- The wall of albums with its search and filters, and the history, stay below.
  The rename card at the side goes.
- The buttons on albums and artists stay, for "this one here bothers me", and
  so do all pages behind the steps.
- Still for administrators only, and not on the phone.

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

## To do

- [ ] **Preview** to click through, in five states: a fresh collection, halfway,
  something running, all done, and all done with a new album. Nothing else is built before it is agreed to.
- [ ] **Wording:** go through every tagging page with three questions: what do I
  see, what am I to do, what happens when I click? A list first, changes after.
- [ ] **The number for step 5:** from the planning that renaming does already.
  Measure first how long that takes for a large library; keep the result rather
  than plan on every visit.
- [ ] **The list for step 3:** settle what counts as scattered, and try it on
  real data, reading only.
- [ ] **The page:** the steps as a component of their own, with tests for which
  step is next, and for when they shrink to one line.
- [ ] **Around it:** five languages, the help in the same order, the style
  guide, the changelog.
- [ ] **At the end:** a review, then watch somebody use it who does not know
  Beacon.

## Open questions

- Is step 3 part of the way at all? Suggested: marked as optional, as many want
  to keep their compilations.
- Do Import and Loudness & tempo stay tabs of their own? Suggested: yes, both
  are another matter.
