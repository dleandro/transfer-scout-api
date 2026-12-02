-- Going down drops every dislike: a likes table with no reaction column can
-- only mean "liked", so keeping those rows would turn them into likes.
DELETE FROM likes WHERE reaction = 'dislike';
ALTER TABLE likes DROP COLUMN reaction;
