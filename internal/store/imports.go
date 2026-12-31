package store

// importTables remember what comes in from another panel, one thing at a time for every account. state is new, reading,
// found, working, done, partly or failed. found is what the archive has to offer, without any password.
const importTables = `
CREATE TABLE imports (user INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, id TEXT NOT NULL UNIQUE, server INTEGER NOT NULL, name TEXT NOT NULL, state TEXT NOT NULL, error TEXT NOT NULL DEFAULT '', found TEXT NOT NULL DEFAULT '',
	task INTEGER NOT NULL DEFAULT 0, at INTEGER NOT NULL);
`
