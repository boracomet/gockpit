package store

// backupTables hold where backups lie, whose they are and how the last ones went. A vault stays when its account is
// deleted, so that the account can come back.
const backupTables = `
CREATE TABLE places (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL, spec TEXT NOT NULL DEFAULT '', off INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL);
INSERT INTO places (id, kind, created) VALUES (1, 'local', 0);
CREATE TABLE vaults (id INTEGER PRIMARY KEY AUTOINCREMENT, account TEXT NOT NULL UNIQUE, secret TEXT NOT NULL, user INTEGER UNIQUE REFERENCES users(id) ON DELETE SET NULL, parent INTEGER REFERENCES users(id) ON DELETE SET NULL,
	server INTEGER NOT NULL, email TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', last INTEGER NOT NULL DEFAULT 0, gone INTEGER NOT NULL DEFAULT 0);
CREATE TABLE snaps (place INTEGER NOT NULL REFERENCES places(id) ON DELETE CASCADE, vault INTEGER NOT NULL REFERENCES vaults(id) ON DELETE CASCADE, id TEXT NOT NULL, at INTEGER NOT NULL, tag TEXT NOT NULL,
	size INTEGER NOT NULL, added INTEGER NOT NULL, PRIMARY KEY (place, id));
CREATE INDEX snaps_vault ON snaps(vault, at);
CREATE TABLE copies (vault INTEGER NOT NULL REFERENCES vaults(id) ON DELETE CASCADE, place INTEGER NOT NULL REFERENCES places(id) ON DELETE CASCADE, ok INTEGER NOT NULL DEFAULT 0, tried INTEGER NOT NULL DEFAULT 0,
	tries INTEGER NOT NULL DEFAULT 0, next INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', PRIMARY KEY (vault, place));
CREATE TABLE backup_plans (user INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, whenever TEXT NOT NULL, keep INTEGER NOT NULL);
`
