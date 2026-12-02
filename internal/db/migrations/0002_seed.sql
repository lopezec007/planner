-- The rows of the fixed vocabularies. The application refers to them by
-- Name; the order here is the order the UI lists them in.

INSERT INTO Item_Types (Name, Key_Prefix) VALUES
    ('ongoing', 'N'),
    ('project', 'P'),
    ('task',    'T');

INSERT INTO Statuses (Name, Is_Closed) VALUES
    ('idea',        false),
    ('backlog',     false),
    ('todo',        false),
    ('in-progress', false),
    ('validating',  false),
    ('done',        true),
    ('cancelled',   true);
