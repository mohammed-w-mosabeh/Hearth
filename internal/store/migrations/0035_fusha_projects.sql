-- What Fusha knows of a project besides its sizes (spec F6): which lock files
-- it has (JSON array, for the command that builds it again), whether its
-- .hearth-keep file keeps all of it, and the program that worked in it when
-- it was last looked at.

ALTER TABLE fusha_projects ADD COLUMN files      TEXT    NOT NULL DEFAULT '[]';
ALTER TABLE fusha_projects ADD COLUMN keep_file  INTEGER NOT NULL DEFAULT 0;
ALTER TABLE fusha_projects ADD COLUMN running_by TEXT    NOT NULL DEFAULT '';
