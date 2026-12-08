<?php
declare(strict_types=1);

function ig_installed_version(): string
{
    static $version;
    if (!isset($version)) {
        $candidate = trim((string) @file_get_contents('/usr/local/libexec/impactguard/version', false, null, 0, 32));
        $version = preg_match('/\A[0-9]{4}\.[0-9]{2}\.[0-9]{2}\.[0-9]{2}\z/', $candidate) === 1 ? $candidate : '';
    }
    return $version;
}

function ig_locale_directory(): string
{
    $version = ig_installed_version();
    return $version === '' ? '' : __DIR__ . '/assets/' . $version . '/locales';
}

function ig_read_locale_json(string $path, int $maxBytes): array
{
    $body = @file_get_contents($path, false, null, 0, $maxBytes + 1);
    if (!is_string($body) || strlen($body) > $maxBytes) {
        return [];
    }
    $decoded = json_decode($body, true, 12);
    return is_array($decoded) ? $decoded : [];
}

function ig_locale(): array
{
    static $resolved;
    if (isset($resolved)) {
        return $resolved;
    }
    $resolved = ['tag' => 'en-US', 'direction' => 'ltr'];
    // Dynamix sets the session locale from Display Settings before rendering a page.
    // Its English setting is an empty string.
    $selected = $_SESSION['locale'] ?? '';
    if (!is_string($selected) || $selected === '' || $selected === 'en_US') {
        return $resolved;
    }
    $directory = ig_locale_directory();
    if ($directory === '') {
        return $resolved;
    }
    $manifest = ig_read_locale_json($directory . '/manifest.json', 32768);
    $entry = $manifest[$selected] ?? null;
    if (is_array($entry) && is_string($entry['tag'] ?? null) &&
        preg_match('/\A[a-z]{2,3}(?:-[A-Za-z0-9]{2,8}){0,3}\z/', $entry['tag']) === 1 &&
        in_array($entry['direction'] ?? null, ['ltr', 'rtl'], true)) {
        $resolved = ['tag' => $entry['tag'], 'direction' => $entry['direction']];
    }
    return $resolved;
}

function ig_messages(): array
{
    static $messages;
    if (!isset($messages)) {
        $locale = ig_locale()['tag'];
        $directory = ig_locale_directory();
        $catalog = $locale === 'en-US' || $directory === ''
            ? []
            : ig_read_locale_json($directory . '/' . $locale . '.json', 1048576);
        $messages = is_array($catalog['messages'] ?? null) ? $catalog['messages'] : [];
    }
    return $messages;
}

function ig_t(string $source): string
{
    $translation = ig_messages()[$source] ?? null;
    return is_string($translation) && $translation !== '' ? $translation : $source;
}

function ig_escape(string $text): string
{
    return htmlspecialchars($text, ENT_QUOTES | ENT_SUBSTITUTE | ENT_HTML5, 'UTF-8');
}

function ig_localize_markup(string $markup): string
{
    if (ig_messages() === []) {
        return $markup;
    }
    // Tokenize only the installed template, before adding CSRF or any runtime data.
    // Preserve the original markup (including SVG and noscript), translating its literal text and human-readable attributes.
    return preg_replace_callback(<<<'REGEX'
~<!--.*?-->|<(script|style)\b[^>]*>.*?</\1\s*>|<(?:[^"'<>]++|"[^"]*"|'[^']*')*>|[^<]+~is
REGEX,
        static function (array $part): string {
            $token = $part[0];
            if (str_starts_with($token, '<!--') || (isset($part[1]) && $part[1] !== '')) {
                return $token;
            }
            if ($token[0] === '<') {
                return preg_replace_callback(<<<'REGEX'
~(\s+)([-\w:]+)(\s*=\s*)(["'])(.*?)\4~s
REGEX,
                    static function (array $attribute): string {
                        $name = strtolower($attribute[2]);
                        if (!in_array($name, ['aria-label', 'placeholder', 'title', 'alt'], true)) {
                            return $attribute[0];
                        }
                        $source = html_entity_decode($attribute[5], ENT_QUOTES | ENT_HTML5, 'UTF-8');
                        $translated = ig_t($source);
                        return $translated === $source ? $attribute[0]
                            : $attribute[1] . $attribute[2] . $attribute[3] . $attribute[4] . ig_escape($translated) . $attribute[4];
                    },
                    $token,
                ) ?? $token;
            }
            if (preg_match('/\A(\s*)(\S(?:.*\S)?)(\s*)\z/s', $token, $pieces) !== 1) {
                return $token;
            }
            $source = html_entity_decode($pieces[2], ENT_QUOTES | ENT_HTML5, 'UTF-8');
            $translated = ig_t($source);
            return $translated === $source ? $token : $pieces[1] . ig_escape($translated) . $pieces[3];
        },
        $markup,
    ) ?? $markup;
}
