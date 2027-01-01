# cues.py: reads when every word is spoken and writes the times the picture and the sound hang on
import json, os
L = json.load(open('lines.json')); gap = {'meet': 2.6, 'parts': 1.5, 'run': 1.5, 'apps': 1.6, 'feel': 1.5, 'memory': 1.6, 'people': 2.0, 'sell': 1.7, 'ways': 1.6, 'end': 2.3}
t = 0; C = {}; spoken = {}
for x in L:
    f = f"voice/{x['id']}.json"; s = x['text']
    if os.path.exists(f): a = json.load(open(f)); st, end = a['character_start_times_seconds'], a['character_end_times_seconds'][-1]
    else: st = [i * .066 for i in range(len(s))]; end = len(s) * .066; print('no voice yet for', x['id'])
    t += gap[x['id']]; C[x['id']] = {'at': round(t, 2), 'end': round(t + end, 2)}; spoken[x['id']] = (s, st, t); t += end
def w(i, word): s, st, t0 = spoken[i]; return round(t0 + st[s.index(word)], 2)
C['w'] = {'panel': w('meet', 'A hosting'), 'go': w('meet', 'written'),
 'tiles': [w('parts', k) for k in ('Websites', 'databases', 'e-mail', 'DNS', 'certificates', 'backups')], 'one': w('parts', 'One program'),
 'from': w('run', 'from five'), 'to': w('run', 'to eight'), 'node': w('run', 'Or Node'), 'python': w('run', 'or Python'), 'web': [w('run', k) for k in ('nginx', 'Apache', 'OpenLiteSpeed')], 'site': w('run', 'site by site'),
 'cp': w('feel', 'cPanel'), 'pl': w('feel', 'Plesk'), 'light': w('feel', 'Light'), 'dark': w('feel', 'or dark'),
 'mcp': w('memory', 'CloudPanel was'), 'mpl': w('memory', 'Virtualmin'), 'rest': w('memory', 'Gockpit'), 'own': w('memory', 'And the panel'), 'acp': w('memory', 'cPanel is'), 'apl': w('memory', 'Plesk, at'),
 'press1': w('apps', 'One click'), 'app': [w('apps', k) for k in ('WordPress', 'A shop', 'A forum', 'Your own')], 'sixty': w('apps', 'Sixty'), 'check': w('apps', 'Every'), 'keep': w('apps', 'every update'),
 'acc': w('people', 'their own'), 'lim': w('people', 'each with'), 'res': w('people', 'Add resellers'), 'srv': w('people', 'Add more'),
 'bill': [w('sell', k) for k in ('WHMCS', 'HostBill')], 'shop': w('sell', 'or a shop'), 'api': w('sell', 'an API'), 'order': w('sell', 'An order'), 'made': w('sell', 'the account'), 'press': w('sell', 'One click'), 'in': w('sell', 'your customer'),
 'click': w('ways', 'Click'), 'term': w('ways', 'open it'), 'line': w('ways', 'or just'), 'seat': w('end', 'The pilot')}
C['total'] = round(t + 4.6, 1)
json.dump(C, open('cues.json', 'w'), indent=1); open('cues.js', 'w').write('window.Q=' + json.dumps(C)); print(C['total'], 's')
