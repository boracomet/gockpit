package store

// More users of a database, besides the one it was made with. The panel does not keep their passwords either.
const dataUsers = `
CREATE TABLE database_users (id INTEGER PRIMARY KEY, database INTEGER NOT NULL REFERENCES databases(id) ON DELETE CASCADE, name TEXT NOT NULL, only_read INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL, UNIQUE (database, name));
`
