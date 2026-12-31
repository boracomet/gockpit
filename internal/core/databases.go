package core

// DBKind is a kind of database customers can have.
type DBKind struct {
	Name  string   `json:"name"`
	Title string   `json:"title"`
	Note  Text     `json:"note"`
	Host  string   `json:"host"`
	Port  int      `json:"port"`
	Tools []string `json:"tools"` // what can open it, the usual one first
}

var DBKinds = []DBKind{
	{"mariadb", "MariaDB", T("for almost every program", "neredeyse her program için"), "localhost", 3306, []string{"phpmyadmin", "adminer"}},
	// "localhost" would lead PHP to the socket of MariaDB.
	{"mysql", "MySQL", T("for programs that ask for the original", "özgün sürümü isteyen programlar için"), "127.0.0.1", 3307, []string{"phpmyadmin", "adminer"}},
	{"postgresql", "PostgreSQL", T("often used with Node.js and Python", "Node.js ve Python ile sık kullanılır"), "127.0.0.1", 5432, []string{"adminer"}},
	{"mongodb", "MongoDB", T("documents instead of tables", "tablo yerine belgeler"), "127.0.0.1", 27017, []string{"adminer"}},
}

// DBKindOf finds a kind, an empty one when there is none of this name.
func DBKindOf(name string) DBKind {
	for _, k := range DBKinds {
		if k.Name == name {
			return k
		}
	}
	return DBKind{}
}

// ToolPort is where the tools for databases answer, next to the panel but apart from it.
func ToolPort(panel int) int {
	if panel == 8445 {
		return 8446
	}
	return 8445
}
