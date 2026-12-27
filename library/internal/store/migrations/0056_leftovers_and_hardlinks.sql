-- A write whose file is as it is to be, with a copy or a backup beside it that
-- could not be removed yet (tagwrite.JournalEntry.Settled).
ALTER TABLE write_journal ADD COLUMN settled INTEGER NOT NULL DEFAULT 0;

-- Whether the run writes files that have a second name too (internal/tagbulk).
ALTER TABLE tag_bulk ADD COLUMN hardlinks INTEGER NOT NULL DEFAULT 0;
