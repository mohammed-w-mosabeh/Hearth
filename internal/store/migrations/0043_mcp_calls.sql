-- What AI clients read (docs/specs/plus.md C7): who, which tool, with what
-- arguments and how much. Not what was sent: that is kept for one hour, in
-- files of their own.
CREATE TABLE mcp_calls (
    id     INTEGER PRIMARY KEY AUTOINCREMENT, -- never used twice: it names the file
    ts     INTEGER NOT NULL, -- unix milliseconds
    client TEXT    NOT NULL,
    tool   TEXT    NOT NULL,
    args   TEXT    NOT NULL, -- as sent, secrets masked
    bytes  INTEGER NOT NULL,
    ms     INTEGER NOT NULL,
    result TEXT    NOT NULL
) STRICT;
