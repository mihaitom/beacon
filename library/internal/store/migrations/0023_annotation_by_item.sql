-- An item's marks across all accounts, for its average rating: the primary
-- key starts with the account and does not serve that.
CREATE INDEX annotation_by_item ON annotation (item_type, item_id);
