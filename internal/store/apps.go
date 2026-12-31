package store

// Programs that are installed in sites, and the newest versions their makers have.
const appTables = `
CREATE TABLE apps (id INTEGER PRIMARY KEY AUTOINCREMENT, site INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE, path TEXT NOT NULL DEFAULT '', app TEXT NOT NULL,
	db INTEGER REFERENCES databases(id) ON DELETE SET NULL, version TEXT NOT NULL DEFAULT '', newest TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL DEFAULT 0, auto TEXT NOT NULL DEFAULT 'off', admin TEXT NOT NULL DEFAULT '',
	live INTEGER REFERENCES apps(id) ON DELETE SET NULL, state TEXT NOT NULL DEFAULT 'new', tried TEXT NOT NULL DEFAULT '', looked INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL, UNIQUE (site, path));
CREATE TABLE releases (app TEXT PRIMARY KEY, data TEXT NOT NULL, at INTEGER NOT NULL);
`
