export WP_CLI_SYSTEM_SETTINGS_PATH="$T/none" WP_CLI_CONFIG_PATH="$T/none" # its usual places lie outside the sandbox
install() {
	mkdir -p "$AT"
	cd "$AT"
	wp core download --version="$VERSION" --quiet
	printf '%s\n' "$DBPASS" | wp config create --dbname="$DBNAME" --dbuser="$DBNAME" --dbhost=localhost --prompt=dbpass --quiet >/dev/null
	wp config set DISALLOW_FILE_EDIT true --raw --quiet
	chmod 640 wp-config.php
	printf '%s\n' "$PASS" | wp core install --url="$URL" --title="$TITLE" --admin_user="$ADMIN" --admin_email="$EMAIL" --skip-email --prompt=admin_password --quiet >/dev/null
	if [ "$LANGUAGE" != en ]; then speak; fi
	wp rewrite structure '/%postname%/' --quiet >/dev/null
	front .
	if [ -n "$MORE" ]; then
		wp plugin install "$MORE" --activate --quiet
		wp plugin verify-checksums "$MORE" --quiet
		[ "$LANGUAGE" = en ] || wp language plugin install "$MORE" "$l" --quiet || true
	fi
	echo "WordPress $(wp core version)"
}
speak() {
	case $LANGUAGE in tr) l=tr_TR ;; de) l=de_DE ;; fr) l=fr_FR ;; es) l=es_ES ;; it) l=it_IT ;; nl) l=nl_NL ;; pt) l=pt_PT ;; pl) l=pl_PL ;; ru) l=ru_RU ;; ar) l=ar ;; *) return 0 ;; esac
	wp language core install "$l" --activate --quiet || echo "The language $l is not there yet."
}
version() { cd "$AT" && wp core version --skip-plugins --skip-themes; }
update() {
	cd "$AT"
	if [ "$(wp core version)" != "$VERSION" ]; then
		wp core update --version="$VERSION" --skip-plugins --skip-themes
		wp core update-db --skip-plugins --skip-themes
	fi
	case $AUTO in
	small) level=--patch ;;
	all) level= ;;
	*) level=no ;;
	esac
	if [ "$level" != no ]; then
		calm wp plugin update --all $level
		calm wp theme update --all $level
	fi
	wp language core update --quiet || true
	wp language plugin update --all --quiet --skip-plugins --skip-themes || true
}
# calm tries a command with the plugins of the site, and without them when one of them breaks it.
calm() { "$@" || "$@" --skip-plugins --skip-themes; }
# pending lists what an update would change, without WordPress itself.
pending() {
	cd "$AT"
	level=
	[ "$AUTO" != small ] || level=--patch
	for kind in plugin theme; do
		wp $kind update --all --dry-run $level --format=csv --fields=name,update_version --skip-plugins --skip-themes 2>/dev/null | sed -e 1d -e '/^[^,]*,[0-9A-Za-z.+_-]*$/!d' -e 's/,/@/' || true
	done
}
# state is what has to stay as it is when a test copy takes the place of the live site.
state() { cd "$AT" && wp option get blog_public --skip-plugins --skip-themes; }

# care tells everything the page about plugins and safety shows, in one go.
care() {
	cd "$AT"
	cat >"$T/care.php" <<'END'
<?php
require_once ABSPATH . 'wp-admin/includes/plugin.php';
require_once ABSPATH . 'wp-admin/includes/update.php';
require_once ABSPATH . WPINC . '/update.php';
if (getenv('WHAT') === 'fresh') { delete_site_transient('update_plugins'); delete_site_transient('update_themes'); }
wp_update_plugins();
wp_update_themes();
$new = get_site_transient('update_plugins'); $newt = get_site_transient('update_themes');
$auto = (array) get_site_option('auto_update_plugins', []); $autot = (array) get_site_option('auto_update_themes', []);
$out = ['plugins' => [], 'themes' => []];
foreach (get_plugins() as $file => $p) {
	$dir = dirname($file);
	$out['plugins'][] = ['name' => $dir === '.' ? basename($file, '.php') : $dir, 'title' => html_entity_decode(wp_strip_all_tags($p['Name'])), 'version' => (string) $p['Version'], 'newest' => (string) ($new->response[$file]->new_version ?? ''),
		'on' => is_plugin_active($file), 'auto' => in_array($file, $auto, true), 'note' => html_entity_decode(wp_trim_words(wp_strip_all_tags($p['Description']), 24))];
}
$now = get_stylesheet(); $parent = get_template();
foreach (wp_get_themes(['errors' => null]) as $slug => $t) {
	$out['themes'][] = ['name' => (string) $slug, 'title' => html_entity_decode((string) $t->get('Name')), 'version' => (string) $t->get('Version'), 'newest' => (string) ($newt->response[$slug]['new_version'] ?? ''),
		'on' => $slug === $now, 'parent' => $slug === $parent && $slug !== $now, 'auto' => in_array($slug, $autot, true)];
}
$is = fn($c) => defined($c) && constant($c);
$config = file_exists(ABSPATH . 'wp-config.php') ? ABSPATH . 'wp-config.php' : dirname(ABSPATH) . '/wp-config.php';
$left = [];
foreach (glob(ABSPATH . '{*.sql,*.sql.gz,*.zip,*.tar,*.tar.gz,*.tgz,*.bak,*.old,*~,wp-config.php?*,wp-config-*.php,phpinfo.php,info.php,installer.php,adminer*.php}', GLOB_BRACE) ?: [] as $f) if (basename($f) !== 'wp-config-sample.php') $left[] = basename($f);
$out += [
	'maintenance' => file_exists(ABSPATH . '.maintenance'),
	'debug' => $is('WP_DEBUG'), 'shows' => $is('WP_DEBUG') && (!defined('WP_DEBUG_DISPLAY') || WP_DEBUG_DISPLAY), 'log' => file_exists(WP_CONTENT_DIR . '/debug.log'),
	'editor' => !$is('DISALLOW_FILE_EDIT') && !$is('DISALLOW_FILE_MODS'),
	'open' => (bool) (fileperms($config) & 7),
	'admin' => (bool) username_exists('admin'),
	'signup' => (bool) get_option('users_can_register'), 'role' => (string) get_option('default_role'),
	'keys' => !defined('AUTH_KEY') || strlen(AUTH_KEY) < 32 || AUTH_KEY === 'put your unique phrase here',
	'https' => str_starts_with((string) get_option('home'), 'https://') && str_starts_with((string) get_option('siteurl'), 'https://'),
	'admins' => array_map(fn($u) => $u->user_login, get_users(['role' => 'administrator', 'number' => 20, 'orderby' => 'ID'])),
	'left' => array_slice($left, 0, 20),
	'hidden' => !get_option('blog_public'),
	'php' => PHP_VERSION,
];
echo "\n=====care=====\n", wp_json_encode($out, JSON_INVALID_UTF8_SUBSTITUTE), "\n";
END
	WHAT=$WHAT wp eval-file "$T/care.php" --skip-plugins --skip-themes
}
# files compares the files of WordPress with the sums its makers publish.
files() { cd "$AT" && { wp core verify-checksums --skip-plugins --skip-themes 2>&1 || true; }; }

# part does something to one plugin or theme. WHAT is: plugin on NAME
part() {
	cd "$AT"
	kind=${WHAT%% *}
	name=${WHAT#* }
	do=${name%% *}
	name=${name#* }
	case $do in
	on) calm wp $kind activate "$name" ;;
	off) calm wp $kind deactivate "$name" ;;
	update) calm wp $kind update "$name" ;;
	all) calm wp $kind update --all ;;
	remove)
		[ $kind = theme ] || calm wp plugin deactivate "$name" || true
		wp $kind delete "$name" --skip-plugins --skip-themes
		;;
	auto) wp $kind auto-updates enable "$name" --skip-plugins --skip-themes ;;
	manual) wp $kind auto-updates disable "$name" --skip-plugins --skip-themes ;;
	add)
		wp $kind install "$name" --skip-plugins --skip-themes
		if [ $kind = plugin ] && ! wp plugin verify-checksums "$name" --skip-plugins --skip-themes >"$T/said" 2>&1; then
			cat "$T/said"
			if grep -q "doesn't verify\|not verify against" "$T/said"; then
				wp plugin delete "$name" --skip-plugins --skip-themes
				exit 1
			fi
		fi
		calm wp $kind activate "$name"
		;;
	esac
}
# mode turns a way of working on or off. WHAT is: debug on
mode() {
	cd "$AT"
	set -- $WHAT
	case "$1 $2" in
	"maintenance on") wp maintenance-mode activate --skip-plugins --skip-themes && printf '%s\n' '<?php $upgrading = time();' >.maintenance ;;
	"maintenance off") rm -f .maintenance ;;
	"debug on")
		wp config set WP_DEBUG true --raw
		wp config set WP_DEBUG_DISPLAY false --raw
		log=$S/.home/wordpress-debug.log
		wp config set WP_DEBUG_LOG "$log"
		;;
	"debug off")
		wp config set WP_DEBUG false --raw
		wp config set WP_DEBUG_DISPLAY false --raw
		wp config set WP_DEBUG_LOG false --raw
		;;
	"editor off") wp config set DISALLOW_FILE_EDIT true --raw ;;
	"open off") chmod o-rwx "$([ -f wp-config.php ] && echo wp-config.php || echo ../wp-config.php)" ;;
	"keys off") wp config shuffle-salts ;;
	"signup off") wp option update users_can_register 0 --skip-plugins --skip-themes && wp option update default_role subscriber --skip-plugins --skip-themes ;;
	"log off") rm -f wp-content/debug.log ;;
	"files off") wp core download --force --skip-content --version="$(wp core version)" ;;
	esac
}
debuglog() { tail -c 60000 "$S/.home/wordpress-debug.log" 2>/dev/null || true; }
password() {
	cd "$AT"
	printf '%s\n' "$PASS" | wp user update "$ADMIN" --prompt=user_pass --skip-email --skip-plugins --skip-themes >/dev/null
}
# A page with a name nobody can guess signs in once, within a minute, and removes itself.
login() {
	cd "$AT"
	rm -f panel-login-*.php
	id=$(wp user get "$ADMIN" --field=ID --skip-plugins --skip-themes)
	f=panel-login-$KEY.php
	cat >"$f" <<END
<?php
unlink(__FILE__);
if (time() > $(($(date +%s) + 60))) { http_response_code(410); exit('This link has ended.'); }
require __DIR__ . '/wp-load.php';
wp_set_auth_cookie($id, false, true);
wp_safe_redirect(admin_url());
END
	echo "$URL/$f"
}
moved() {
	cd "$AT"
	if [ -n "$DBPASS" ]; then
		wp config set DB_NAME "$DBNAME" --quiet
		wp config set DB_USER "$DBNAME" --quiet
		P=$DBPASS php -r '$f = file_exists("wp-config.php") ? "wp-config.php" : "../wp-config.php"; $n = 0;
			$t = preg_replace_callback("/(define\(\s*([\x22\x27])DB_PASSWORD\\2\s*,\s*)(?:\x27(?:[^\x27\\\\]|\\\\.)*\x27|\x22(?:[^\x22\\\\]|\\\\.)*\x22)/", fn($m) => $m[1] . var_export(getenv("P"), true), file_get_contents($f), 1, $n);
			$n === 1 && file_put_contents($f, $t) || exit(1);' # the password stays out of the list of processes
	fi
	wp config delete WP_HOME --quiet 2>/dev/null || true
	wp config delete WP_SITEURL --quiet 2>/dev/null || true
	for from in "$OLDURL" "http://${OLDURL#https://}"; do
		wp search-replace "$from" "$URL" --all-tables --precise --skip-columns=guid --skip-plugins --skip-themes --report=false --quiet
	done
	[ ! -f .htaccess ] || change .htaccess -e "s|^RewriteBase .*|RewriteBase $SUB/|" -e "s|^\(RewriteRule \. \)[^ ]*/*index.php|\1$SUB/index.php|"
	if [ -n "$TRIAL" ]; then
		wp option get blog_public --skip-plugins --skip-themes >"$S/.home/blog_public"
		wp option update blog_public 0 --skip-plugins --skip-themes --quiet
	elif [ -n "$LIVE" ]; then
		wp option update blog_public "$LIVE" --skip-plugins --skip-themes --quiet
	fi
	wp cache flush --quiet --skip-plugins --skip-themes 2>/dev/null || true
}
