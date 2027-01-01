# sound.py OUT.wav: music and mix. The music is an own composition, computed here; nobody's recording is in it. Needs numpy, scipy, ffmpeg.
import numpy as np, json, subprocess, sys
from scipy.signal import butter, sosfilt, fftconvolve
from scipy.io import wavfile
R = 48000; Q = json.load(open('cues.json')); W = Q['w']; T = Q['total']; n = int(T * R); rng = np.random.default_rng(11)
mus, fx, vo = np.zeros((n, 2)), np.zeros((n, 2)), np.zeros(n)
filt = lambda x, f, kind: sosfilt(butter(2, f, kind, fs=R, output='sos'), x, axis=0)
def put(b, x, t, g=1, pan=0):
    i = int(t * R)
    if i < 0 or i >= n: return
    x = x[:n - i]; b[i:i + len(x), 0] += x * g * np.sqrt((1 - pan) / 2); b[i:i + len(x), 1] += x * g * np.sqrt((1 + pan) / 2)
hz = lambda m: 440 * 2 ** ((m - 69) / 12); sec = lambda d: np.arange(int(d * R)) / R
def pluck(m, d=2.4, bright=1):   # a warm string, plucked
    t = sec(d); f = hz(m); return sum(np.sin(2 * np.pi * f * k * t * (1 + 2e-4 * k * k)) * np.exp(-t * (1.7 + 1.5 * k)) * bright ** (k - 1) / k ** 1.5 for k in range(1, 7)) * np.minimum(1, t / .003)
def bell(m, d=2.6):
    t = sec(d); f = hz(m); return (np.sin(2 * np.pi * f * t) * np.exp(-t * 2.4) + .3 * np.sin(2 * np.pi * f * 2.76 * t) * np.exp(-t * 6)) * np.minimum(1, t / .002)
def pad(ms, d):
    t = sec(d); x = np.zeros_like(t)
    for m in ms:
        for c in (-.06, 0, .05): x += np.sin(2 * np.pi * hz(m + c) * t + m) + .35 * np.sin(4 * np.pi * hz(m + c) * t) + .12 * np.sin(6 * np.pi * hz(m + c) * t)
    return x * np.minimum(1, t / 1.1) * np.clip((d - t) / 1.6, 0, 1) / len(ms) / 3
def low(m, d):
    t = sec(d); return (np.sin(2 * np.pi * hz(m) * t) + .3 * np.sin(4 * np.pi * hz(m) * t)) * np.minimum(1, t / .02) * np.exp(-t * 1.3)
def kick():
    t = sec(.28); return np.sin(2 * np.pi * (48 * t + 22 * (1 - np.exp(-t * 26)) / 26 * 4)) * np.exp(-t * 15) * np.minimum(1, t / .002)
def brush(d=.1): t = sec(d); return filt(rng.normal(size=len(t)) * np.exp(-t * 48), [3800, 9500], 'band')

B = 60 / 104; bar = 4 * B; start = .35
day = [([57, 61, 64, 69], 45), ([54, 57, 61, 66], 42), ([50, 57, 62, 66], 38), ([52, 56, 59, 64], 40)]            # A  F#m  D  E
night = [([54, 57, 61, 64], 42), ([50, 54, 57, 61], 38), ([54, 57, 61, 64], 42), ([52, 56, 59, 62], 40)]          # F#m7  Dmaj7  F#m7  E7
tune = [[(0, 73), (1, 76), (1.5, 78), (2.5, 76)], [(0, 73), (1, 69), (2, 71), (3, 73)], [(0, 74), (1, 78), (1.5, 81), (3, 78)], [(0, 76), (1.5, 74), (2.5, 71)]]
dark0, dark1, last = W['dark'], Q['people']['at'] - 1.3, Q['end']['at'] - .3
k = 0; t = start
while t < T - .8:
    dark = dark0 <= t < dark1; fin = t > Q['end']['end'] - .4; ch, b = (night if dark else day)[k % 4]
    if fin: ch, b = day[0]
    put(mus, pad(ch, bar + 1.5), t, .16 if not dark else .2)
    if t > 1.5: put(mus, low(b, bar), t, .19); put(mus, low(b, B * 1.4), t + 2.5 * B, .11)
    order = [0, 2, 1, 3, 2, 1, 3, 2]
    for j in range(8):
        if fin and j > 4: break
        if dark and j % 2: continue
        put(mus, pluck(ch[order[j]] + 12, 2, .8), t + j * B / 2 + rng.normal(0, .004), (.075 if j % 4 else .1) * (.75 if dark else 1), [-.4, .4, -.15, .25][j % 4])
    if t > Q['meet']['end'] - 2 and not dark and not fin:
        for j in range(8): put(mus, brush(), t + j * B / 2, .03 if j % 2 else .014, .25)
        for j in (0, 2, 2.5): put(mus, kick(), t + j * B, .15)
    if not dark and not fin and (k // 4) % 2 == 0 or t > last and not fin:
        for q, m in tune[k % 4]: put(mus, bell(m), t + q * B, .038, .15)
    if fin:
        for q, m in ((0, 69), (.5, 73), (1, 76), (1.5, 81)): put(mus, bell(m, 3.4), t + q * B, .06, .1 * q)
        break
    k += 1; t += bar
ir = rng.normal(size=(int(1.9 * R), 2)) * np.exp(-sec(1.9) * 3.3)[:, None]; ir = filt(ir, 4200, 'low'); ir /= np.sqrt((ir ** 2).sum(0))
wet = np.stack([fftconvolve(mus[:, c], ir[:, c])[:n] for c in (0, 1)], 1); mus = filt(mus * .8 + wet * .45, 7500, 'low')

def read(p): return np.frombuffer(subprocess.run(['ffmpeg', '-v', 'error', '-i', p, '-f', 'f32le', '-ac', '1', '-ar', str(R), '-'], capture_output=True, check=True).stdout, np.float32).astype(float)
ids = ['meet', 'parts', 'run', 'apps', 'feel', 'memory', 'people', 'sell', 'ways', 'end']
for i in ids: x = read(f'voice/{i}.mp3'); j = int(Q[i]['at'] * R); x = x[:n - j]; vo[j:j + len(x)] += x
F = {k: (lambda x: x / np.abs(x).max())(read(f'fx/{k}.mp3')) for k in ('whoosh', 'pop', 'plop', 'thud', 'keys', 'chime')}
def eff(k, t, g, pan=0, cut=None):
    x = F[k]; x = x[np.argmax(np.abs(x) > .05):]
    if cut: x = x[:int(cut * R)] * np.minimum(1, (cut - sec(cut)[:len(x)]) / .15)
    put(fx, x, t, g, pan)
def motor(t, d, g, f0, f1, pan0, pan1):   # the small propeller, coming or going
    q = sec(d); f = f0 + (f1 - f0) * q / d; ph = 2 * np.pi * np.cumsum(f) / R; x = sum(np.sin(ph * h + h) / h for h in (1, 2, 3, 4, 5)) * (.75 + .25 * np.sin(ph / 3)); x = filt(x, 900, 'low') * np.sin(np.pi * q / d) ** 1.5
    pan = np.linspace(pan0, pan1, len(q)); i = int(t * R); x = x[:n - i]; pan = pan[:len(x)]; fx[i:i + len(x), 0] += x * g * np.sqrt((1 - pan) / 2); fx[i:i + len(x), 1] += x * g * np.sqrt((1 + pan) / 2)
motor(.05, 2.7, .10, 88, 70, -.8, .5); eff('whoosh', .35, .16, 0)
for i in ids[1:]: eff('whoosh', Q[i]['at'] - 1.25, .13, .2)
for j, a in enumerate(W['tiles']): eff('pop', a - .1, .16, -.5 + .15 * j)
eff('plop', W['one'] + .4, .22, -.2)
for a in (W['node'], W['python']): eff('pop', a, .15, -.4)
for j, a in enumerate(W['web']): put(fx, bell([73, 76, 81][j], 1.2), a + .25, .05, -.1)
for j in range(13): put(fx, brush(.05), W['from'] + .15 + (W['to'] - W['from'] + .35) * (j + .5) / 13, .05, -.4 + j * .05)
eff('plop', W['press1'] - .2, .18, -.3)
for a in (*W['app'], W['sixty'], W['check'], W['keep']): eff('pop', a - .1, .13, -.1)
eff('thud', W['acp'] + .7, .46, -.6); eff('thud', W['apl'] + .7, .4, -.4)
eff('plop', W['cp'] - .2, .2, -.4); eff('plop', W['pl'] - .05, .2, -.1)
eff('thud', W['mcp'] + .7, .42, -.4); eff('thud', W['mpl'] + .7, .34, -.1); eff('pop', W['rest'] + .1, .2, .4); put(fx, bell(81, 1.8), W['rest'] + .16, .07, .4); put(fx, bell(85, 1.8), W['own'] + .1, .05, .4)
for a in (W['acc'], W['acc'] + .2, W['res'], W['res'] + .5, W['res'] + .65, W['srv'] + .1, W['srv'] + .38, W['srv'] + .66): eff('pop', a, .11, -.2)
for a in (*W['bill'], W['shop'], W['order']): eff('pop', a - .1, .13, -.3)
for j in range(4): put(fx, bell([73, 76, 78, 81][j], 1.1), W['made'] - .1 + j * .24, .045, -.1)
eff('plop', W['press'] + .45, .2, -.1)
for a in (W['click'], W['term']): eff('plop', a, .18, -.2)
eff('keys', W['line'] + .15, .22, -.2, 1.25); put(fx, bell(85, 1.4), W['line'] + 1.7, .07, -.2)
eff('chime', W['seat'] - .1, .10, .2); motor(Q['end']['end'] + 1.0, 3.2, .10, 72, 104, .3, .95)

# the music steps back while somebody speaks
env = filt(np.convolve(np.abs(vo), np.ones(2400) / 2400, 'same'), 3, 'low'); duck = 1 - .5 * np.clip(env / .03, 0, 1)
rms = lambda x: np.sqrt((x ** 2).mean()); act = np.abs(vo) > .01; v = vo / np.sqrt((vo[act] ** 2).mean()) * .13
m = mus / rms(mus) * .033 * duck[:, None] * np.minimum(1, (T - np.arange(n) / R) / 2.2)[:, None]
mix = v[:, None] + m + fx * .55; pk = np.abs(mix).max(); print('peak', round(pk, 2))
if pk > .92: mix = np.tanh(mix / .92) * .92 / np.tanh(pk / .92)
wavfile.write(sys.argv[1], R, (mix * 32767).astype(np.int16))
