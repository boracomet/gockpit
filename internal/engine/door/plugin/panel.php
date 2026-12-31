<?php

// Written by the panel. Changes in this file are lost.
// Ties mail in the browser to the panel: it lets people in who come from there with a ticket, and leads them back to the
// page where they change the password, the answer while they are away, filters and spam.
class panel extends rcube_plugin
{
    private $ticket;

    public function init(): void
    {
        $this->add_texts('localization/');
        $this->add_hook('startup', [$this, 'startup']);
        $this->add_hook('authenticate', [$this, 'authenticate']);
        $this->add_hook('settings_actions', [$this, 'settings']);
        $this->register_action('plugin.panel', [$this, 'leave']);
    }

    public function startup(array $args): array
    {
        $ask = $_GET['_ticket'] ?? '';
        if (!is_string($ask) || $ask === '') {
            return $args;
        }
        $this->ticket = $this->redeem($ask);
        $rcmail = rcmail::get_instance();
        if (!empty($_SESSION['user_id'])) {
            if ($this->ticket === null || strcasecmp((string) $_SESSION['username'], $this->ticket['user']) === 0) {
                $rcmail->output->redirect(['_task' => 'mail']);
            }
            $rcmail->kill_session(); // somebody else was here before
        }
        if ($this->ticket !== null) {
            $args['task'] = 'login';
            $args['action'] = 'login';
        }

        return $args;
    }

    public function authenticate(array $args): array
    {
        if ($this->ticket !== null) {
            $args['user'] = $this->ticket['user'];
            $args['pass'] = $this->ticket['password'];
            $args['cookiecheck'] = false;
            $args['valid'] = true;
            $this->ticket = null;
        }

        return $args;
    }

    public function settings(array $args): array
    {
        if ($this->facts() !== null) {
            $args['actions'][] = ['action' => 'plugin.panel', 'class' => 'password', 'label' => 'more', 'domain' => 'panel', 'title' => 'moretitle'];
        }

        return $args;
    }

    // leave takes the owner of the mailbox to the page of the panel. The panel checks the password again by itself, so
    // nobody gets further with this than with the mailbox.
    public function leave(): void
    {
        $rcmail = rcmail::get_instance();
        $facts = $this->facts();
        if ($facts === null || empty($_SESSION['user_id'])) {
            $rcmail->output->redirect(['_task' => 'settings']);
        }
        $code = bin2hex(random_bytes(24));
        $dir = '{{home}}/back';
        foreach (glob($dir . '/*') ?: [] as $old) {
            if (filemtime($old) < time() - 120) {
                @unlink($old);
            }
        }
        file_put_contents($dir . '/' . hash('sha256', $code), json_encode(['user' => $_SESSION['username'], 'password' => $rcmail->decrypt($_SESSION['password'])]), LOCK_EX);
        $url = $facts['panel'] . '/mailbox/in?' . http_build_query(['server' => $facts['server'], 'code' => $code]);
        header('Referrer-Policy: no-referrer');
        header('Cache-Control: no-store');
        // The page may be shown inside a frame of the settings, so the whole window has to go.
        $url = json_encode($url, JSON_HEX_TAG | JSON_HEX_AMP | JSON_HEX_APOS | JSON_HEX_QUOT | JSON_UNESCAPED_SLASHES);
        exit("<!doctype html><title>…</title><script>top.location.replace($url)</script>");
    }

    private function facts(): ?array
    {
        $facts = json_decode((string) @file_get_contents('{{etc}}/mail.json'), true);

        return !empty($facts['panel']) && !empty($facts['server']) ? $facts : null;
    }

    // redeem takes a ticket. Each works once and only for a minute.
    private function redeem(string $ask): ?array
    {
        if (!preg_match('/^[a-zA-Z0-9]{20,80}$/', $ask)) {
            return null;
        }
        $name = hash('sha256', $ask);
        $raw = @file_get_contents('{{etc}}/tickets/' . $name);
        $ticket = $raw === false ? null : json_decode($raw, true);
        if (!is_array($ticket) || ($ticket['until'] ?? 0) < time()) {
            return null;
        }
        $used = '{{home}}/used/' . $name;
        $mark = @fopen($used, 'x');
        if ($mark === false) {
            return null;
        }
        fclose($mark);
        foreach (glob('{{home}}/used/*') ?: [] as $old) {
            if (filemtime($old) < time() - 3600) {
                @unlink($old);
            }
        }

        return $ticket;
    }
}
