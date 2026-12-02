-- Planner 2.1.0: bookmarked views.
--
-- A bookmark is a named snapshot of how a user had the page: the view
-- (Table, Timeline, Matrix), the filters and the search text, Nested or
-- Flat, the sort, the columns, the width and the History switch. Each user
-- has their own, private to them, in an order of their choosing, and they
-- go with the user, like the preferences. A row each (rather than one
-- preference holding them all) so that two tabs changing two bookmarks do
-- not overwrite each other, and so that a bookmark keeps its ID, which is
-- its address in the page (#/view/<ID>), through renames and moves.

-- Snapshot is a JSON object from a preference's key (view, flat, sort,
-- filters, history, ...) or "search" to its value as a string, the form
-- GET /api/users/{id}/prefs has; the application validates each value as
-- it validates the preference (store package). Names are unique per user
-- whatever the case (UN_User_Bookmarks_Name).
CREATE TABLE User_Bookmarks (
    ID          serial       NOT NULL,
    User_ID     smallint     NOT NULL,
    Name        varchar(60)  NOT NULL,
    Sort_Order  int          NOT NULL DEFAULT 0,      -- position in the user's list
    Snapshot    jsonb        NOT NULL,
    Created_UTC timestamp(0) NOT NULL DEFAULT UTC_Now(),
    Updated_UTC timestamp(0) NOT NULL DEFAULT UTC_Now(),
    CONSTRAINT PK_User_Bookmarks PRIMARY KEY (ID),
    CONSTRAINT FK_User_Bookmarks_User_ID FOREIGN KEY (User_ID) REFERENCES Users (ID) ON DELETE CASCADE,
    CONSTRAINT CK_User_Bookmarks_Name CHECK (Name <> '' AND Name = btrim(Name)),
    CONSTRAINT CK_User_Bookmarks_Snapshot CHECK (jsonb_typeof(Snapshot) = 'object')
);

CREATE UNIQUE INDEX UN_User_Bookmarks_Name ON User_Bookmarks (User_ID, lower(Name));
