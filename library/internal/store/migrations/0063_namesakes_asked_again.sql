-- Artists who share a name all got the picture and the similar artists of the
-- best known one. They are asked about again, and keep what they have until then.
UPDATE artist_info SET fetched_at = 0 WHERE artist_id IN (
	SELECT id FROM artist WHERE lower(name) IN (SELECT lower(name) FROM artist GROUP BY lower(name) HAVING count(*) > 1));
