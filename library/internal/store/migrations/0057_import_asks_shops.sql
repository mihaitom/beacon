-- Albums MusicBrainz does not have are looked for in the shops now
-- (connect/core/shop_match.py), those it was asked about before as well.
DELETE FROM import_answer WHERE match IS NULL;
