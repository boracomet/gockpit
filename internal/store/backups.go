package store

// backupTables hold where backups lie, whose they are and how the last ones went. A vault stays when its account is
// deleted, so that the account can come back. A place without an owner belongs to the administrators.
const backupTables = `
CREATE TABLE depots (id INTEGER PRIMARY KEY AUTOINCREMENT, owner INTEGER REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL, spec TEXT NOT NULL DEFAULT '', off INTEGER NOT NULL DEFAULT 0,
	shared TEXT NOT NULL DEFAULT 'none', whenever TEXT NOT NULL DEFAULT '', keep INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL);
CREATE INDEX depots_owner ON depots(owner);
INSERT INTO depots (id, kind, shared, created) VALUES (1, 'local', 'all', 0);
CREATE TABLE depot_shares (place INTEGER NOT NULL REFERENCES depots(id) ON DELETE CASCADE, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, PRIMARY KEY (place, user));
CREATE TABLE vaults (id INTEGER PRIMARY KEY AUTOINCREMENT, account TEXT NOT NULL UNIQUE, secret TEXT NOT NULL, user INTEGER UNIQUE REFERENCES users(id) ON DELETE SET NULL, parent INTEGER REFERENCES users(id) ON DELETE SET NULL,
	server INTEGER NOT NULL, email TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', last INTEGER NOT NULL DEFAULT 0, gone INTEGER NOT NULL DEFAULT 0);
CREATE TABLE snaps (place INTEGER NOT NULL REFERENCES depots(id) ON DELETE CASCADE, vault INTEGER NOT NULL REFERENCES vaults(id) ON DELETE CASCADE, id TEXT NOT NULL, at INTEGER NOT NULL, tag TEXT NOT NULL,
	size INTEGER NOT NULL, added INTEGER NOT NULL, PRIMARY KEY (place, id));
CREATE INDEX snaps_vault ON snaps(vault, at);
CREATE TABLE copies (vault INTEGER NOT NULL REFERENCES vaults(id) ON DELETE CASCADE, place INTEGER NOT NULL REFERENCES depots(id) ON DELETE CASCADE, ok INTEGER NOT NULL DEFAULT 0, tried INTEGER NOT NULL DEFAULT 0,
	tries INTEGER NOT NULL DEFAULT 0, next INTEGER NOT NULL DEFAULT 0, last INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', PRIMARY KEY (vault, place));
CREATE TABLE backup_plans (user INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, whenever TEXT NOT NULL, keep INTEGER NOT NULL);
CREATE TABLE imports (id INTEGER PRIMARY KEY AUTOINCREMENT, stage TEXT NOT NULL UNIQUE, owner INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, server INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
	domain TEXT NOT NULL DEFAULT '', state TEXT NOT NULL, found TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', user INTEGER REFERENCES users(id) ON DELETE SET NULL, task INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL);
`

// moveTables remember an account that moves to another server, and afterwards the old copy until somebody deletes it.
// state is going, away (the sites are paused for the last round), moved, clearing or failed.
const moveTables = `
CREATE TABLE moves (user INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, source INTEGER NOT NULL REFERENCES servers(id), target INTEGER NOT NULL REFERENCES servers(id), at INTEGER NOT NULL,
	state TEXT NOT NULL, synced INTEGER NOT NULL DEFAULT 0, rest TEXT NOT NULL DEFAULT '{}');
`
