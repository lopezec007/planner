-- Pinned bookmarks.
--
-- A bookmark its user has pinned shows in the title bar, beside the
-- Bookmarks button, so it is one click away; the others stay in the menu.
-- Pinned ones keep the order of the user's list (Sort_Order).
ALTER TABLE User_Bookmarks ADD COLUMN Is_Pinned boolean NOT NULL DEFAULT false;
