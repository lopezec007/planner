-- Planner schema, version 1 (Planner 2.0.0).
--
-- Until 2.0 Planner kept its data in a SQLite file; this is the same data in
-- PostgreSQL, in a schema of its own ("planner") of the database it shares
-- with the Burrow portal and the other apps. `planner import-sqlite` copies a
-- 1.x file into it.
--
-- Naming is the suite's (Title_Case tables and columns; PK_/UN_/FK_/CK_/IX_
-- names). The identifiers are deliberately NOT double-quoted, so PostgreSQL
-- folds them to lower case in the catalogue: `SELECT Title FROM Items` and
-- `select title from items` are the same query, and psql's \d shows the
-- lower-case names. (Quoting them would make every query need the quotes.)
--
-- Column types: *_UTC columns are `timestamp(0)` holding UTC wall time; the
-- API writes them as "2026-12-01T18:30:00Z". Start and end dates are `date`:
-- a day with no time zone, whose "today" is the client's.
--
-- Users are not here. Planner's sessions run with the search path
-- "planner, core", so `Users` is the portal's table in its Core schema (ID,
-- Name, Color, Is_Virtual, Is_Admin are all an app may read) and the foreign
-- keys below point at it. What only Planner knows about a user is in
-- User_Profiles.

DO $$
BEGIN
    IF to_regclass(format('%I.Users', current_schema())) IS NOT NULL THEN
        RAISE EXCEPTION 'schema % has a Users table of its own: Planner''s users are the portal''s, in the Core schema', current_schema();
    END IF;
    IF to_regclass('Users') IS NULL THEN
        RAISE EXCEPTION 'there is no Users table in the search path (%): Planner 2.0 runs behind Burrow, whose Core schema holds the users and must follow Planner''s own in the search path', current_setting('search_path');
    END IF;
END $$;


-- ---------------------------------------------------------------------------
-- Helper functions
-- ---------------------------------------------------------------------------

-- Current UTC wall time as timestamp(0) (the T-SQL GETUTCDATE()). It is the
-- time the transaction began, so every row one transaction stamps gets the
-- same value.
CREATE FUNCTION UTC_Now() RETURNS timestamp(0)
    LANGUAGE sql STABLE
    RETURN (now() AT TIME ZONE 'UTC')::timestamp(0);


-- ---------------------------------------------------------------------------
-- The fixed vocabularies (rows in 0002_seed.sql; the application knows them
-- by Name, which is what the API says, and never adds to them)
-- ---------------------------------------------------------------------------

-- What an item is. Key_Prefix starts the keys of its items ("T-12") and
-- Next_Num is the number the next one gets: numbers are per type, start at 1
-- and are never used twice, also not after a delete. CreateItem takes one
-- with a single UPDATE ... RETURNING, whose row lock makes two concurrent
-- creations wait for each other.
CREATE TABLE Item_Types (
    ID         smallserial NOT NULL,
    Name       varchar(15) NOT NULL,                 -- 'ongoing', 'project', 'task'
    Key_Prefix char(1)     NOT NULL,                 -- 'N' (not 'O': it reads as a zero), 'P', 'T'
    Next_Num   int         NOT NULL DEFAULT 1,
    CONSTRAINT PK_Item_Types PRIMARY KEY (ID),
    CONSTRAINT UN_Item_Types UNIQUE (Name),
    CONSTRAINT UN_Item_Types_Key_Prefix UNIQUE (Key_Prefix),
    CONSTRAINT CK_Item_Types_Next_Num CHECK (Next_Num >= 1)
);

-- Where a project or task stands. A closed status (done, cancelled) is what
-- "closed_at", the Active filter and the effort options' guard go by.
CREATE TABLE Statuses (
    ID        smallserial NOT NULL,
    Name      varchar(15) NOT NULL,                  -- 'idea', 'backlog', 'todo', 'in-progress', 'validating', 'done', 'cancelled'
    Is_Closed bool        NOT NULL,
    CONSTRAINT PK_Statuses PRIMARY KEY (ID),
    CONSTRAINT UN_Statuses UNIQUE (Name)
);


-- ---------------------------------------------------------------------------
-- Items: ongoing areas, projects, and the tasks under either
-- ---------------------------------------------------------------------------
-- The rules that depend on an item's type are the application's (store
-- package): only a task has a parent, urgency, importance, effort and the
-- blocked flag, and its parent is never a task; an ongoing item has neither a
-- status nor dates; only ongoing items and projects have a colour of their
-- own.
--
-- Deleting is soft: Deleted_UTC is set and the row stays, so a delete can be
-- undone. Deleting a parent deletes its live children with it, marked
-- Is_Deleted_With_Parent, and restoring the parent restores exactly those (a
-- task that was deleted on its own before stays deleted).
--
-- A deleted item must not keep a user from being removed in the portal, so
-- its owner and assignee are moved aside into Deleted_Owner_ID and
-- Deleted_Assignee_ID, which are plain numbers and no foreign keys, and come
-- back on restore if the users are still there. A live item's Owner_ID and
-- Assignee_ID do stop the portal from deleting the user.
CREATE TABLE Items (
    ID                     serial       NOT NULL,
    Item_Type_ID           smallint     NOT NULL,
    Num                    int          NOT NULL,               -- the number in Key
    Key                    varchar(15)  NOT NULL,               -- "N-1", "P-4", "T-12": what people call the item
    Parent_ID              int,
    Title                  varchar(255) NOT NULL,
    Description            text         NOT NULL DEFAULT '',    -- Markdown
    Owner_ID               smallint,
    Assignee_ID            smallint,
    Status_ID              smallint,
    Start_Date             date,
    Is_Start_Firm          bool         NOT NULL DEFAULT false, -- a date that cannot move, as opposed to a plan
    End_Date               date,
    Is_End_Firm            bool         NOT NULL DEFAULT false,
    Urgency                smallint,                            -- 0-10
    Importance             smallint,                            -- -1 ("not important at all") to 10
    Effort_Minutes         bigint,                              -- one of the effort_options setting's values when it was set
    Is_Blocked             bool         NOT NULL DEFAULT false, -- blocked by something that is not an item
    Color                  char(7),                             -- "#rrggbb"; null = the type's colour from Settings
    Sort_Order             int          NOT NULL DEFAULT 0,     -- position among the items with the same parent
    Created_UTC            timestamp(0) NOT NULL DEFAULT UTC_Now(),
    Updated_UTC            timestamp(0) NOT NULL DEFAULT UTC_Now(),
    Deleted_UTC            timestamp(0),
    Is_Deleted_With_Parent bool         NOT NULL DEFAULT false,
    Deleted_Owner_ID       smallint,
    Deleted_Assignee_ID    smallint,
    CONSTRAINT PK_Items PRIMARY KEY (ID),
    CONSTRAINT UN_Items_Key UNIQUE (Key),
    CONSTRAINT UN_Items_Num UNIQUE (Item_Type_ID, Num),
    CONSTRAINT FK_Items_Item_Type_ID FOREIGN KEY (Item_Type_ID) REFERENCES Item_Types (ID),
    CONSTRAINT FK_Items_Parent_ID FOREIGN KEY (Parent_ID) REFERENCES Items (ID),
    CONSTRAINT FK_Items_Owner_ID FOREIGN KEY (Owner_ID) REFERENCES Users (ID),
    CONSTRAINT FK_Items_Assignee_ID FOREIGN KEY (Assignee_ID) REFERENCES Users (ID),
    CONSTRAINT FK_Items_Status_ID FOREIGN KEY (Status_ID) REFERENCES Statuses (ID),
    CONSTRAINT CK_Items_Num CHECK (Num >= 1),
    CONSTRAINT CK_Items_Parent CHECK (Parent_ID <> ID),
    CONSTRAINT CK_Items_Title CHECK (Title <> ''),
    CONSTRAINT CK_Items_Urgency CHECK (Urgency BETWEEN 0 AND 10),
    CONSTRAINT CK_Items_Importance CHECK (Importance BETWEEN -1 AND 10),
    CONSTRAINT CK_Items_Effort_Minutes CHECK (Effort_Minutes > 0),
    CONSTRAINT CK_Items_Color CHECK (Color ~ '^#[0-9a-fA-F]{6}$'),
    -- A live item has nothing moved aside, and a deleted one points at no user.
    CONSTRAINT CK_Items_Deleted CHECK (
        CASE WHEN Deleted_UTC IS NULL
             THEN NOT Is_Deleted_With_Parent AND Deleted_Owner_ID IS NULL AND Deleted_Assignee_ID IS NULL
             ELSE Owner_ID IS NULL AND Assignee_ID IS NULL
        END)
);

CREATE INDEX IX_Items_Parent_ID ON Items (Parent_ID) WHERE Parent_ID IS NOT NULL;
-- What the portal's "may this user be deleted?" looks up.
CREATE INDEX IX_Items_Owner_ID ON Items (Owner_ID) WHERE Owner_ID IS NOT NULL;
CREATE INDEX IX_Items_Assignee_ID ON Items (Assignee_ID) WHERE Assignee_ID IS NOT NULL;

-- Every status an item has had, the one it was created with first. The
-- newest row of an item in a closed status is when it was closed.
CREATE TABLE Status_History (
    ID          serial       NOT NULL,
    Item_ID     int          NOT NULL,
    Status_ID   smallint     NOT NULL,
    Changed_UTC timestamp(0) NOT NULL DEFAULT UTC_Now(),
    CONSTRAINT PK_Status_History PRIMARY KEY (ID),
    CONSTRAINT FK_Status_History_Item_ID FOREIGN KEY (Item_ID) REFERENCES Items (ID),
    CONSTRAINT FK_Status_History_Status_ID FOREIGN KEY (Status_ID) REFERENCES Statuses (ID)
);

CREATE INDEX IX_Status_History_Item_ID ON Status_History (Item_ID, ID);

-- "Blocker_ID has to be finished before Blocked_ID": between projects and
-- tasks, never forming a cycle (the application checks both, with every
-- writer of this table and of Items one at a time). Rows are listed in the
-- order they were made, which is the order of ID.
CREATE TABLE Dependencies (
    ID          serial       NOT NULL,
    Blocker_ID  int          NOT NULL,
    Blocked_ID  int          NOT NULL,
    Created_UTC timestamp(0) NOT NULL DEFAULT UTC_Now(),
    CONSTRAINT PK_Dependencies PRIMARY KEY (ID),
    CONSTRAINT UN_Dependencies UNIQUE (Blocker_ID, Blocked_ID),
    CONSTRAINT FK_Dependencies_Blocker_ID FOREIGN KEY (Blocker_ID) REFERENCES Items (ID),
    CONSTRAINT FK_Dependencies_Blocked_ID FOREIGN KEY (Blocked_ID) REFERENCES Items (ID),
    CONSTRAINT CK_Dependencies_Self CHECK (Blocker_ID <> Blocked_ID)
);

CREATE INDEX IX_Dependencies_Blocked_ID ON Dependencies (Blocked_ID);

-- Files attached to items. The contents are in the database on purpose: a
-- dump of the schema is the whole of Planner's data. Deleting is soft, as
-- for items.
CREATE TABLE Attachments (
    ID          serial       NOT NULL,
    Item_ID     int          NOT NULL,
    File_Name   varchar(255) NOT NULL,               -- the base name, without directories
    Media_Type  varchar(255) NOT NULL,               -- e.g. image/jpeg, "text/plain; charset=utf-8"
    Size_Bytes  int          NOT NULL,               -- the length of Data, so that listings need not read it
    Data        bytea        NOT NULL,
    Created_UTC timestamp(0) NOT NULL DEFAULT UTC_Now(),
    Deleted_UTC timestamp(0),
    CONSTRAINT PK_Attachments PRIMARY KEY (ID),
    CONSTRAINT FK_Attachments_Item_ID FOREIGN KEY (Item_ID) REFERENCES Items (ID),
    CONSTRAINT CK_Attachments_File_Name CHECK (File_Name <> ''),
    CONSTRAINT CK_Attachments_Size_Bytes CHECK (Size_Bytes > 0)
);

CREATE INDEX IX_Attachments_Item_ID ON Attachments (Item_ID);


-- ---------------------------------------------------------------------------
-- Settings and what belongs to one user
-- ---------------------------------------------------------------------------

-- Settings shared by everyone, one row per setting that has been changed
-- (the application has the defaults and validates the values). Name is the
-- key the API uses: week_start, color_task, effort_options, ...
CREATE TABLE Settings (
    ID    smallserial NOT NULL,
    Name  varchar(63) NOT NULL,
    Value text        NOT NULL,
    CONSTRAINT PK_Settings PRIMARY KEY (ID),
    CONSTRAINT UN_Settings UNIQUE (Name)
);

-- What only Planner knows about a user: the chip label shown in the Owner
-- and Assignee columns (Short) and the key that assigns them from the
-- keyboard (Hotkey, one lower-case letter that no two users share). A user
-- without a row, or with a null in one, has the default: a label made from
-- the name, and no key. The row goes when the portal deletes the user.
CREATE TABLE User_Profiles (
    User_ID     smallint     NOT NULL,
    Short       varchar(3),
    Hotkey      char(1),
    Created_UTC timestamp(0) NOT NULL DEFAULT UTC_Now(),
    CONSTRAINT PK_User_Profiles PRIMARY KEY (User_ID),
    CONSTRAINT FK_User_Profiles_User_ID FOREIGN KEY (User_ID) REFERENCES Users (ID) ON DELETE CASCADE,
    CONSTRAINT UN_User_Profiles_Hotkey UNIQUE (Hotkey),
    CONSTRAINT CK_User_Profiles_Short CHECK (Short <> ''),
    CONSTRAINT CK_User_Profiles_Hotkey CHECK (Hotkey ~ '^\S$')
);

-- Preferences of one user (view, sort, filters, ...), one row per preference
-- that differs from its default. Name is the key the API uses.
CREATE TABLE User_Prefs (
    User_ID smallint    NOT NULL,
    Name    varchar(63) NOT NULL,
    Value   text        NOT NULL,
    CONSTRAINT PK_User_Prefs PRIMARY KEY (User_ID, Name),
    CONSTRAINT FK_User_Prefs_User_ID FOREIGN KEY (User_ID) REFERENCES Users (ID) ON DELETE CASCADE
);

-- The scratch pads: free text, replaced whole on every save. The row with no
-- user is the pad everyone shares; each user can have one of their own, which
-- goes with the user. A pad that was never written has no row.
CREATE TABLE Scratch_Pads (
    ID          serial       NOT NULL,
    User_ID     smallint,
    Content     text         NOT NULL,
    Updated_UTC timestamp(0) NOT NULL DEFAULT UTC_Now(),
    CONSTRAINT PK_Scratch_Pads PRIMARY KEY (ID),
    CONSTRAINT UN_Scratch_Pads_User_ID UNIQUE (User_ID),
    CONSTRAINT FK_Scratch_Pads_User_ID FOREIGN KEY (User_ID) REFERENCES Users (ID) ON DELETE CASCADE
);

-- At most one shared pad (a UNIQUE constraint lets any number of nulls in).
CREATE UNIQUE INDEX UN_Scratch_Pads_Shared ON Scratch_Pads ((User_ID IS NULL)) WHERE User_ID IS NULL;
