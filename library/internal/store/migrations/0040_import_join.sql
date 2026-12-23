-- What somebody said about two albums of the import folder: that they are
-- one, or that they are not (internal/importing). An album's id there holds
-- as long as its folder keeps its name.
CREATE TABLE import_join (
    a        TEXT    NOT NULL, -- the lesser id of the two
    b        TEXT    NOT NULL,
    -- below the import folder, as the disk writes them: forgotten with them
    folder_a TEXT    NOT NULL,
    folder_b TEXT    NOT NULL,
    joined   INTEGER NOT NULL, -- 0 for taken apart
    PRIMARY KEY (a, b)
);
