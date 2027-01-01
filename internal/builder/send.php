
// Takes in what visitors write. It runs as the customer, like every program of this website. Works with PHP 5.6 and newer.
function field($name, $most) {
	$v = isset($_POST[$name]) && is_string($_POST[$name]) ? trim(str_replace("\r\n", "\n", $_POST[$name])) : '';
	if (!preg_match('//u', $v) || strlen($v) > $most) {
		return null;
	}
	return preg_replace('/[\x00-\x08\x0b-\x1f\x7f]/', '', $v);
}
// What a sum looks like: as the prices on the page do.
function money($shop, $cents) {
	$point = $shop['point'] === '' ? ($cents % 100 ? '.' : '') : $shop['point'];
	$whole = number_format((int) ($cents / 100), 0, '', $point === '.' ? ',' : '.');
	return $shop['before'] . $whole . ($point === '' ? '' : $point . sprintf('%02d', $cents % 100)) . $shop['after'];
}
function leave($form, $mark) {
	header('Cache-Control: no-store');
	header('Location: ' . $form['back'] . '#' . $mark . '-' . $form['n'], true, 303);
	exit;
}

// How many of each thing were ordered since somebody counted them.
function sold($file) {
	$v = $file ? json_decode(stream_get_contents($file), true) : null;
	return is_array($v) ? $v : array();
}

umask(0077);
// A style sheet that hides what is sold out. The pages themselves are files and do not know it.
if ($_SERVER['REQUEST_METHOD'] === 'GET' && isset($_GET['stock'])) {
	header('Content-Type: text/css; charset=utf-8');
	header('Cache-Control: no-store');
	$file = @fopen($box . '/stock.json', 'r');
	if ($file) {
		flock($file, LOCK_SH);
	}
	$sold = sold($file);
	foreach ($forms as $id => $form) {
		foreach ($form['shop'] ? $form['shop']['goods'] : array() as $i => $x) {
			if ($x[2] !== null && (isset($sold[$x[3]]) ? (int) $sold[$x[3]] : 0) >= $x[2]) {
				$at = '#good-' . $id . '-' . ($i + 1);
				echo $at . ' .buy label { display: none } ' . $at . " .out { display: block }\n";
			}
		}
	}
	exit;
}
$id = isset($_POST['form']) && is_string($_POST['form']) ? $_POST['form'] : '';
if ($_SERVER['REQUEST_METHOD'] !== 'POST' || !isset($forms[$id])) {
	header('Location: index.html', true, 303);
	exit;
}
$form = $forms[$id];
// Only the pages of this website may send here.
$from = isset($_SERVER['HTTP_ORIGIN']) ? parse_url($_SERVER['HTTP_ORIGIN'], PHP_URL_HOST) : null;
$here = parse_url('http://' . (isset($_SERVER['HTTP_HOST']) ? $_SERVER['HTTP_HOST'] : ''), PHP_URL_HOST);
if (isset($_SERVER['HTTP_ORIGIN']) && $from !== $here) {
	http_response_code(403);
	exit;
}
// People do not see this field. Robots fill it in, and they need not know that nobody reads it.
if (!empty($_POST['website'])) {
	leave($form, 'sent');
}
$name = field('name', 200);
$email = field('email', 200);
$text = field('message', 10000);
$shop = $form['shop'];
if (!$name || strpos($name, "\n") !== false || (!$text && !$shop) || $text === null || !$email || !filter_var($email, FILTER_VALIDATE_EMAIL)) {
	leave($form, 'wrong');
}
$more = array();
foreach ($form['asks'] as $i => $ask) {
	$v = field('ask' . ($i + 1), 1000);
	if ($v === null) {
		leave($form, 'wrong');
	}
	if ($v !== '') {
		$more[] = array('title' => $ask, 'text' => $v);
	}
}
$total = '';
$take = array();
if ($shop) {
	$sum = 0;
	foreach ($shop['goods'] as $i => $x) {
		$n = field('count' . ($i + 1), 10);
		if ($n === '' || $n === '0') {
			continue;
		}
		if ($n === null || !ctype_digit($n) || (int) $n > $shop['most']) {
			leave($form, 'wrong');
		}
		$sum += (int) $n * $x[1];
		if ($x[2] !== null) {
			$take[$x[3]] = array($x[2], (isset($take[$x[3]]) ? $take[$x[3]][1] : 0) + (int) $n);
		}
		$more[] = array('title' => (int) $n . ' × ' . $x[0], 'text' => money($shop, (int) $n * $x[1]));
	}
	$phone = field('phone', 60);
	$address = field('address', 1000);
	if (!$more || !$phone || strpos($phone, "\n") !== false || $address === null) {
		leave($form, 'wrong');
	}
	if ($shop['carry'] > 0) {
		$carry = $shop['free'] > 0 && $sum >= $shop['free'] ? 0 : $shop['carry'];
		$more[] = array('title' => $shop['delivery'], 'text' => money($shop, $carry));
		$sum += $carry;
	}
	$total = money($shop, $sum);
	$more[] = array('title' => $shop['total'], 'text' => $total);
	$more[] = array('title' => $shop['phone'], 'text' => $phone);
	if ($address !== '') {
		$more[] = array('title' => $shop['address'], 'text' => $address);
	}
}

$now = time();
$who = substr(md5(__FILE__ . date('Ymd') . $_SERVER['REMOTE_ADDR']), 0, 8);
if (!is_dir($box) && !@mkdir($box, 0700)) {
	leave($form, 'wrong');
}
$all = $mine = 0;
$there = preg_grep('/^[0-9]{10}-[0-9a-f]{16}\.json$/', scandir($box));
foreach ($there as $f) {
	if ((int) substr($f, 0, 10) > $now - 3600) {
		$all++;
		$mine += substr($f, 11, 8) === $who ? 1 : 0;
	}
}
if ($mine >= 5 || $all >= 60 || count($there) >= 1000) {
	leave($form, 'later');
}
// Two orders at once must not both get the last one, so the file stays locked until this order is written.
if ($take) {
	$stock = @fopen($box . '/stock.json', 'c+');
	if (!$stock || !flock($stock, LOCK_EX)) {
		leave($form, 'wrong');
	}
	$sold = sold($stock);
	foreach ($take as $key => $x) {
		$sold[$key] = (isset($sold[$key]) ? (int) $sold[$key] : 0) + $x[1];
		if ($sold[$key] > $x[0]) {
			leave($form, 'short');
		}
	}
}
$m = array('at' => $now, 'page' => $form['page'], 'name' => $name, 'email' => $email, 'text' => $text, 'more' => $more, 'total' => $total, 'mailed' => false);
$file = $box . '/' . $now . '-' . $who . substr(md5(uniqid(mt_rand(), true)), 0, 8) . '.json';
if (@file_put_contents($file, json_encode($m), LOCK_EX) === false) {
	leave($form, 'wrong');
}
if ($take) {
	$known = array();
	foreach ($forms as $x) {
		foreach ($x['shop'] ? $x['shop']['goods'] : array() as $y) {
			$known[$y[3]] = true;
		}
	}
	ftruncate($stock, 0);
	rewind($stock);
	fwrite($stock, json_encode(array_intersect_key($sold, $known)));
	fclose($stock);
}
if ($form['to'] !== '' && function_exists('mail')) {
	$body = $name . ' <' . $email . ">\n\n";
	foreach ($more as $x) {
		$body .= $x['title'] . ': ' . $x['text'] . "\n";
	}
	$body .= ($more ? "\n" : '') . $text . "\n\n-- \n" . $site . ' · ' . $form['page'] . "\n";
	$head = 'From: ' . $sender . "\r\nReply-To: " . $email . "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64";
	if (@mail($form['to'], '=?UTF-8?B?' . base64_encode($form['subject']) . '?=', chunk_split(base64_encode($body), 76, "\n"), $head)) {
		$m['mailed'] = true;
		@file_put_contents($file, json_encode($m), LOCK_EX);
	}
}
leave($form, 'sent');
