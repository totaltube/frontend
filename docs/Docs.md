# Totaltube Frontend Documentation

Glossary
* [Template filters, tags and helper overview](#template-filters-tags-and-helper-overview)
* [Server Configuration and Deployment](#server-configuration-and-deployment)
* [Global Configuration](#global-configuration)
* [Site translation file](#site-translation-file)
* [Comments System](#comments-system)
* [Command Line Interface](#command-line-interface)
* [HTTPS Configuration](#https-configuration)
* [Site configuration](#site-configuration)
* [Site templates](#site-templates)
* [Available special tags in templates](#available-special-tags-in-templates)
* [Functions, available in templates and custom functions.](#functions-available-in-templates-and-custom-functions)
* [Variables, available in template files and custom functions.](#variables-available-in-template-files-and-custom-functions)
* [Special variables, available in different template files.](#special-variables-available-in-different-template-files)
* [Custom functions](#custom-functions)
* [Types, used in site templates and custom functions](Types.md)
* [Site javascript build system](#site-javascript-build-system)
* [Site css build system](#site-css-build-system)

## Template filters, tags and helper overview

Available custom filters: `dump`, `splitUp`, `from`, `max`, `translate`, `thumb`, `thumb_template`, `boolean`, `string`, `htmlentities`, `base64_raw_url`.

Available custom tags: `dynamic`, `fetch`, `link`, `canonical`, `alternates`, `alternate`, `sitemap_alternates`, `page_link`, `cdata`, `prevnext`, `sort`, `repeat`, `dilute`.

### Template/global function families

Templates provide compression/encoding/hash helpers (`flate`, `gzip`, `base64`, `base64_url`, `base64_raw_url`, `pack_json`, `unpack_json`, `md5`, `sha*`, `hmac_*`, `cloudflare_hmac`), formatting helpers (`time8601`, `duration8601`, `time_ago`, `format_duration`, `htmlentities`, `slugify`), i18n helpers (`translate`, `translate_title`, `translate_description`, `translate_query`), routing helpers (`link`), assets (`static`), pagination (`pagination`), parsing (`parse_iframe`), and content/API helpers documented below.

Request-bound helpers such as `cookies`, `headers`, `ip`, `country()`, `country_group()`, `set_cookie()`, `redirect_to()`, and `custom_send()` are available when rendering a live request. Use them in dynamic or uncached contexts when response mutation matters.

## Server Configuration and Deployment

### Running in Development Mode

To start Totaltube Frontend in development mode, run:

```shell
./bin/totaltube-frontend -c global-config.toml start
```
In development mode, compilation errors for JavaScript and CSS will be output to the console window.

### Running as a Service
To install Totaltube Frontend as a service on Linux or FreeBSD:
1. Copy the binary to /usr/local/bin:
```cp bin/totaltube-frontend /usr/local/bin/```
2. Install as a service:
```totaltube-frontend install```
3. Start the service:
```systemctl start totaltube-frontend```
4. View logs:
```journalctl -u totaltube-frontend -f```

## Global Configuration

The global configuration file (`global-config.toml`) contains settings for the entire application:

```toml
[general]
port = 8380 # HTTP server port
real_ip_header = "" # Header to get real client IP
api_url = "http://minion-api-server/api/v1" # URL of Minion API
api_secret = "secret" # Secret key for Minion API
api_timeout = "5s" # API request timeout
debug = false # Enable debug mode
canonical_no_pagination = false # If true, canonical/alternate urls are without pagination
frame_ancestors = ["*"] # Default frame ancestors for CSP (affects video embed page)
toplist_thumb_formats = ["n", "m"] # Default thumb formats for toplist data given to trade scripts. Formats are tried in order, the first one present in the content is used. Sites may override it with their own toplist_thumb_formats
models_min_content = 0 # Minimum number of content items a model must have to be listed and indexed. 0 disables. Models with a known count below it are hidden from lists/fetch/sitemap and get noindex; unknown counts stay included (fail-open) pending the backend's lazy baseline. Requires minion migration 29 before enabling; older backends ignore the floor. Sites may override it with their own models_min_content
categories_min_content = 0 # Minimum number of site content items a category must have to be listed (categories list, get_categories_list, {% fetch "categories" %}, sitemap) and indexed (X-Robots-Tag: noindex, follow on the category page). 0 disables. Counts are per-site (what is actually visible after release/site-filter), lazily cached on the minion for 60 minutes; unknown counts are fail-open. Older minions ignore it. Sites may override it
channels_min_content = 0 # Same as categories_min_content, for channels

# Exclusions for index listings (requires updated minion; older minions ignore them). Sites may override each sub-table
[exclude.top_content] # top content page (CTR index) and get_top_content
categories = ["gay", "shemale"] # category slugs
tags = [] # exact tags
custom = ["no_index"] # keys of site boolean indexed custom fields; content where the field is true is excluded
[exclude.popular] # popular page (/content sort=popular)
[exclude.category] # category page popular listing and get_category_top
[exclude.top_categories] # top categories page and get_top_categories: excludes the categories themselves and their thumbnail videos

[frontend]
sites_path = "sites" # Path to sites directory
secret_key = "random-secret" # Secret key for security
captcha_key = "" # reCAPTCHA site key
captcha_secret = "" # reCAPTCHA secret key
max_dmca_minute = 5 # DMCA requests limit per minute
captcha_whitelist = [] # Email whitelist for DMCA

[database]
path = "database" # Database files path
backup_path = "database-backup" # Backup path

[cache_timeouts]
content_item = "1 hour" # Cache timeout for content item and embed
search = "1 hour" # Cache timeout for search
search_pagination = "1 hour" # Cache timeout for search pagination
popular = "30 minutes" # Cache timeout for popular
popular_pagination = "30 minutes" # Cache timeout for popular pagination
new = "30 minutes" # Cache timeout for new
new_pagination = "30 minutes" # Cache timeout for new pagination
long = "30 minutes" # Cache timeout for long
long_pagination = "30 minutes" # Cache timeout for long pagination
model = "60 minutes" # Cache timeout for model
model_pagination = "60 minutes" # Cache timeout for model pagination
models = "60 minutes" # Cache timeout for models
models_pagination = "60 minutes" # Cache timeout for models pagination
category = "3 minutes" # Cache timeout for category
category_pagination = "30 minutes" # Cache timeout for category pagination
channel = "60 minutes" # Cache timeout for channel
channel_pagination = "60 minutes" # Cache timeout for channel pagination
top_content = "3 minutes" # Cache timeout for top content 
top_content_pagination = "30 minutes" # Cache timeout for top content pagination
top_categories = "3 minutes" # Cache timeout for top categories
top_categories_pagination = "30 minutes" # Cache timeout for top categories pagination

[comments]
items_per_page = 30 # Number of comments per page
max_replies = 200 # Maximum number of replies to fetch per comment
separate_comments_by_lang = false # Keep comments separate per language
separate_comments_by_site = true # Keep comments separate per site
admin_emails = ["admin@example.com"] # List of admin email addresses for comment moderation
```

### Proof-of-Work (`require_pow`)

Universal browser proof-of-work used from custom routes and prehooks via
`require_pow({bits, ttl})`. There is **no automatic search gate** anymore —
attach a prehook (or call `require_pow` from a custom route) when a page
should roast bots.

The solver page is **HTTP 403** (`Cache-Control: private,no-store`,
`X-Robots-Tag: noindex,nofollow`). The browser still renders it, solves the
PoW in a Web Worker (pure-JS SHA-256, leading-zero-bit difficulty) and comes
back with a signed `_sp` proof. `/_sp_verify` (POST, per host) issues the
proof; it has its own inflight pool and bypasses the global throttle.

All settings live in the **global** `global-config.toml` under `[general]`.
They are not per-site. A site only decides *whether* to call `require_pow`
(prehook or custom route). Old `search_pow_*` keys are still read if the new
`pow_*` key is missing.

| key | default | what it is |
|-----|---------|------------|
| `pow_secret` | derived, see below | HMAC key for challenge/proof tokens. If unset: `search_pow_secret`, else HMAC of `[frontend] secret_key`, else HMAC of `api_secret`. If all of those are empty, `require_pow` does nothing (fail-open). You normally **do not set this**. |
| `pow_difficulty` | `21` | Default leading-zero bits when JS calls `require_pow()` without `bits`. Clamped to `[8..28]`. `21` ≈ 0.7–0.9s desktop JS; `25` is several seconds. JS `bits` always wins over this default. |
| `pow_challenge_ttl` | `"2 minutes"` | How long the unsolved challenge token is valid (time to finish the solver page). |
| `pow_proof_ttl` | `"5 minutes"` | Replay window of a solved proof when JS passes a positive `ttl`. Bound to host+path+query+session. `require_pow({ttl: 0})` ignores this and uses a ~90s one-shot floor so the redirect-back can complete. |
| `pow_challenge_max_inflight` | `0` | Max concurrent solver-page generations. Extra requests get `429` + `Retry-After` (no backlog). `0` = unlimited. |
| `pow_verify_max_inflight` | `0` | Max concurrent `POST /_sp_verify` solves. Same `429` behavior. `0` = unlimited. |

```toml
[general]
# optional; leave unset to derive from secret_key / api_secret
# pow_secret = "..."
# pow_difficulty = 21
# pow_challenge_ttl = "2 minutes"
# pow_proof_ttl = "5 minutes"
# pow_challenge_max_inflight = 0
# pow_verify_max_inflight = 0
```

Typical search prehook (`extensions/prehook-search.js`) — roast every query
that has no Referer; SE bots and referred visitors pass:

```javascript
function render() {
    if (typeof require_pow !== "function") return
    if ((headers["Referer"] || headers["referer"] || "") !== "") return
    if (typeof is_se_bot === "function" && is_se_bot()) return
    var pending = require_pow({bits: 21, ttl: 0})
    if (pending) return pending // 403 solver; do not fall through
}
```

## Site translation file

Each site can have an optional `config-translations.toml` file next to its `config.toml`. This file stores site-specific translations for strings used by `translate()`, `translate_title()`, `translate_description()`, `translate_query()`, and the `translate` filter.

Recommended format:

```toml
[translations.ru]
"Categories" = "Категории"
"Search" = "Поиск"

[translations.de]
"Categories" = "Kategorien"
"Search" = "Suche"
```

Rules:

- Language sections use `[translations.<language_code>]`, for example `[translations.ru]` or `[translations.zh-Hans]`.
- Keys are original strings from templates or custom JavaScript calls.
- Values are translated strings for that language.
- The file is merged with translations from `config.toml`; site-specific entries from `config-translations.toml` can add or override translations for the same language/string.
- The `translate` command reads this file, fills missing strings, normalizes language key casing, removes orphaned strings that are no longer used, and saves the file in `[translations.<language_code>]` format.
- In development/watch mode, changes to `config-translations.toml` are picked up like changes to `config.toml`.

Template example:

```django
<h1>{{ translate("Categories") }}</h1>
```

Custom JavaScript example:

```javascript
function pageTitle() {
  return translate("Search")
}
```

### Comments System

The comments system supports user comments on content items with the following features:

**Authentication**: Users authenticate via JWT tokens passed in the `X-Comment-Token` header. The token is obtained from the Totaltube Global authentication service.

**Admin Privileges**: Users with emails listed in `[comments].admin_emails` have special privileges:
- Can delete any comment (not just their own)
- See full content of deleted comments (non-admins see placeholders)

**API Endpoints** (mounted at `/api-comments` by default):
- `GET /list` - List comments for content
- `GET /thread` - Get replies thread for a comment
- `POST /add` - Add new comment
- `POST /delete` - Delete comment (own comment for regular users, any comment for admins)
- `POST /{commentId}/like` - Like a comment
- `POST /{commentId}/dislike` - Dislike a comment

**Deleted Comments**: 
- Comments with `status=deleted` and no replies are hidden
- Comments with `status=deleted` but with replies remain visible as placeholders to preserve thread context
- Non-admin users see placeholder text/avatars instead of original content

### Host routing behavior

Frontend selects site config by normalized request `Host` header. Hosts can come from site directory names, site aliases and language domain settings.

- If there are no sites on disk, or request host doesn't match any configured site host, alias, or language domain, frontend returns **HTTP 404**.
- `localhost` can use `default_domain` or first available host as a local-development fallback.
- Dedicated language domains use clean URLs without language prefix.

## Command Line Interface
Totaltube Frontend supports the following commands:
```
start         - start the server
install       - install as a service
backup        - reserved backup command; currently does nothing
translate     - run translation workflow
cleanup-sites - cleanup sites data
```
Options:
```
-c, --config FILE   - path to config file (default: global-config.toml)
```
## HTTPS Configuration

For production environments, it's recommended to run Totaltube Frontend behind a reverse proxy like Nginx that handles HTTPS:

```nginx
server {
    listen 443 ssl;
    server_name your-site.com;

    ssl_certificate /path/to/cert.pem;
    ssl_certificate_key /path/to/key.pem;

    location / {
        proxy_pass http://localhost:8380;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```
## Site configuration

In site templates directory must be `config.toml`. In this file in `[routes]` section you should define your routes for different pages of your site. Example:
```toml
[routes]
# if url is "" - this means it will not be served. Also you can just not specify url for some route to not serve it.
top_categories = "/" # URL of page with top categories sorted by ctr
top_content = "/top" # URL of page with top content sorted by ctr.
autocomplete = "/autocomplete" # URL of autocomplete api
search = "/search/{query}" # URL of search page
popular = "/best" # URL of popular page
new = "/new" # URL of new content page
long = "/long" # URL of long content page
model = "/pornstar/{slug}" # URL of model page, must have {slug} or {id} param
models = "/porstar-list" # URL of models page
category = "/category/{slug}" # URL of category page, must have {slug} or {id} param
channel = "/channel/{slug}" # URL of channel page, must have {slug} or {id} param
content_item = "/content/{category}/{slug}" # URL of content item page, must have {slug} or {id} param. Can have {category} param - main category of content, optional
static_page = "/blog-page/{slug}" # URL of static page, must have {slug} or {id} param
static_pages = "/blog-pages" # URL of static pages list
static_pages_pagination = "/blog-pages/{page}" # URL of static pages list with pagination
fake_player = "/player/{slug}" # URL of fake video player, can have {slug} or {id} param
video_embed = "/embed/{slug}" # URL of video embed for hosted video
dmca = "/dmca" # dmca report uri
out = "/c" # URL of out script
language_template = "/{lang}{route}" #template for language id in route for multilingual sites if multi_language is true
no_detect_language = false # if true, will not auto detect language from Accept-Language header
no_redirect_default_language = false # if true, will not redirect to default language URI if no lang cookie is set (route without {lang} in route)
```
If route is blank - it will not be served by script.

In `[routes.custom]` section you can define some custom routes in format `route_name = "/path/to/site"`. For each of these routes you must create
file `route-{route_name}.js` in which must be 4 functions:
- `cacheKey()` must return the key for caching page on this route. Use route params or querystring params to create some unique cache key.
- `cacheTtl()` must return the ttl for cache of page.
- `prepare()` must return object with some custom vars available in page template.
- `render()` defines how to render this page. If this function returns nothing, script will try to render template with name `custom-{route_name}.twig`.
  If this function returns string or some other data - it will be used as output. If this function returns object, json will be the output.

### Detailed description of `route-{route_name}.js`

Each `route-{route_name}.js` file must export the following four functions:

*   **`cacheKey()`**
    *   **Purpose:** Defines a unique key for caching the page.
    *   **Returns:** A string that will be used as part of the cache key. Use route parameters or querystring parameters to create a unique cache key.
    *   **Example:**
        ```javascript
        function cacheKey() {
            // Assuming the URL route is: /my-custom-route/{id}?param=value
            const id = config.params.id; // Access route parameters
            const queryParam = config.query.param; // Access querystring parameters
            return `my_route_page_${id}_${queryParam}`;
        }
        ```

*   **`cacheTtl()`**
    *   **Purpose:** Defines the time-to-live (TTL) for the page cache.
    *   **Returns:** An integer (in seconds) representing the duration for which the page will be cached. `0` or a negative value disables caching.
    *   **Example:**
        ```javascript
        function cacheTtl() {
            return 3600; // Cache the page for 1 hour (3600 seconds)
        }
        ```

*   **`prepare()`**
    *   **Purpose:** Prepares data that will be available in the `Pongo2` (Twig) template context.
    *   **Returns:** A JavaScript object. The properties of this object will become available variables in your `custom-{route_name}.twig` template.
    *   **Example:**
        ```javascript
        function prepare() {
            // Data can be fetched from an API, database, etc.
            const userData = fetch('https://api.example.com/user/1').Json();
            return {
                pageTitle: 'My Custom Page',
                greeting: 'Hello from prepare!',
                user: userData
            };
        }
        ```

*   **`render()`**
    *   **Purpose:** Defines how the page will be rendered. This is the most flexible function, allowing full control over the HTTP response.
    *   **Returns:**
        *   **Nothing (or `undefined`):** If the function returns nothing, an attempt will be made to render the `custom-{route_name}.twig` template. The context for the template will include data from `prepare()` and other global variables.
        *   **A JavaScript object:** If a JavaScript object is returned, it will be automatically serialized to JSON and sent to the client with `Content-Type: application/json` (unless overridden by a header).
        *   **A string:** The string will be sent as is. `Content-Type: text/html` will be set by default, unless overridden.
        *   **A byte array (JS `Uint8Array`):** The data will be sent as is. Useful for returning binary data such as images.
        *   **The result of `redirect(url, [code])`:** An HTTP redirect to the specified URL will be performed. `code` defaults to 302, but 301 can be specified.
        *   **The result of `custom_send(data, [status, key1, value1, key2, value2, ...])`:** Returns a special object (`customSendRet`) that signals to the Go backend to send custom data with optional status and additional headers. **Must be explicitly returned from `render()`**.

    *   **Examples:**
        ```javascript
        // Example 1: Template rendering (render() returns nothing)
        function render() {
            // Simply use custom-my-route.twig
        }

        // Example 2: Returning JSON (automatic serialization)
        function render() {
            add_header('X-Custom-Header', 'Hello JSON'); // Add a custom header
            return {
                status: 'success',
                message: 'This is a JSON response from JS object!'
            };
        }

        // Example 3: Returning JSON using custom_send for explicit control
        function render() {
            const jsonData = {
                status: 'explicit',
                message: 'This is a JSON response using custom_send!'
            };
            // IMPORTANT: custom_send must be returned
            return custom_send(JSON.stringify(jsonData), 'Content-Type', 'application/json', 'X-Custom-Header', 'Explicit JSON', 'status', 201);
        }

        // Example 4: Returning HTML as a string
        function render() {
            add_header('Content-Type', 'text/html; charset=utf-8');
            return '<h1>Hello, World!</h1><p>This is an HTML page from JS.</p>';
        }

        // Example 5: Returning arbitrary data (e.g., an image)
        function render() {
            // Assume we have an image byte array
            const imageData = new Uint8Array([/* ...image bytes... */]);
            add_header('Content-Type', 'image/png');
            return imageData;
        }

        // Example 6: Performing a redirect
        function render() {
            return redirect('/new-path', 301); // Redirect with 301 status code
        }
        ```

### Available Variables and Functions in `route-{route_name}.js`

The following global variables and functions are available within `cacheKey()`, `cacheTtl()`, `prepare()`, and `render()` functions:

*   **`config`**: The site configuration object. Contains settings from `config.toml` (e.g., `config.General.MultiLanguage`, `config.Routes.Home`).
*   **`fetch(url)`**: A function for making HTTP requests. It has a chaining style (`fetch(url).WithMethod('POST').WithJsonData({...}).Json()`). See "Custom functions -> `fetch(url string)`" for more details.
*   **`nocache`**: A boolean value. `true` if the page is requested with a `nocache` parameter.
*   **`redirect(url, [code])`**: A function for performing an HTTP redirect. `url` is the redirection target, `code` is the HTTP status code (defaults to `302`).
*   **`cookies`**: An object containing all cookies from the current request. Keys are cookie names, values are their content.
*   **`headers`**: An object containing all headers from the current request. Keys are header names, values are their content.
*   **`ip`**: A string containing the client's IP address.
*   **`country()`**: A function that returns the client's country code (e.g., "US", "RU").
*   **`country_group()`**: A function that returns the client's country group.
*   **`set_cookie(name, value, expire)`**: A function for setting an HTTP cookie.
    *   `name`: The cookie name (string).
    *   `value`: The cookie value (any type, will be converted to a string).
    *   `expire`: The cookie's expiration time. Can be a `Date` object, `Duration` (e.g., `10 * time.Minute`), `int64` or `int` (number of days).
*   **`add_header(name, value)`**: A function for adding an HTTP header to the response.
*   **`custom_send(data, [status, key1, value1, key2, value2, ...])`**: A function that returns a special object (`customSendRet`) that signals to the Go backend to send custom data with optional status and additional headers. **Must be explicitly returned from `render()`**.
    *   `data`: The main data to send (string or byte array).
    *   `status` (optional): The HTTP status code (defaults to `200`).
    *   `key1, value1, ...` (optional): Key-value pairs for additional HTTP headers (e.g., `'Content-Type', 'application/json'`).
*   **`require_pow(options)`**: A universal proof-of-work gate for custom routes and prehooks. Returns `nil` when the request already carries a valid proof for the current URL; otherwise returns a `custom_send` payload (**HTTP 403**, `Cache-Control: private,no-store`, `X-Robots-Tag: noindex,nofollow`, solver HTML) which **must be returned from `render()`** so the client solves it first. Intended for dynamic routes / prehooks only (`cacheTtl = 0`).
    ```javascript
    function render() {
        // challenge only visitors without the marker cookie
        if (typeof cookies["visitor"] === "undefined") {
            var pending = require_pow({bits: 24, ttl: 0})
            if (pending) return pending
        }
        return "OK"
    }
    ```
    *   `bits`: PoW difficulty, clamped to `[8..28]`; higher means a slower solve. Defaults to `21` when missing.
    *   `ttl`: seconds the proof stays valid; `0` (default) limits the proof to the current click (a short floor window covers the solve round-trip). After solving, the browser is redirected back to the same URL with a signed one-time proof parameter.
    *   Signing key is `pow_secret` (alias `search_pow_secret`). If both are empty it is derived from `[frontend] secret_key`, then `api_secret`. Only if those are empty too does the gate fail open.
*   **`is_se_bot()`**: Returns `true` when the request IP matches **baked-in** Googlebot / Bingbot / Yandex / Baidu CIDRs **or** the [sefinek crawlers list](https://raw.githubusercontent.com/sefinek/trusted-ips-whitelist/main/lists/all-crawlers-ips.json) **or** the minion whitelist. Matching is by IP, not User-Agent. Sefinek refreshes about once a day; if that URL is down the last successful snapshot stays in cache and the baked-in ranges still work. A lookup error returns `false` so a hiccup never skips the gate.
    ```javascript
    if (typeof is_se_bot === "function" && is_se_bot()) return
    ```
*   **`is_ai_bot()`**: Same IP match against [AI crawlers](https://raw.githubusercontent.com/sefinek/trusted-ips-whitelist/main/lists/all-ai-ips.json) (GPTBot, ChatGPT-User, Perplexity, ClaudeBot, …). Error → `false`.
    ```javascript
    if (typeof is_ai_bot === "function" && is_ai_bot()) return
    ```
*   **`is_monitoring_bot()`**: Same IP match against [monitoring probes](https://raw.githubusercontent.com/sefinek/trusted-ips-whitelist/main/lists/all-monitoring-ips.json) (UptimeRobot, Pingdom, StatusCake, …). Error → `false`.
    ```javascript
    if (typeof is_monitoring_bot === "function" && is_monitoring_bot()) return
    ```
*   **`is_infrastructure_bot()`**: Same IP match against [infrastructure IPs](https://raw.githubusercontent.com/sefinek/trusted-ips-whitelist/main/lists/all-infrastructure-ips.json) (DNS resolvers, CDNs, known platform ranges). Error → `false`.
    ```javascript
    if (typeof is_infrastructure_bot === "function" && is_infrastructure_bot()) return
    ```
*   **`log(...args)`**: A function for writing debug messages to the server log. Useful for troubleshooting custom route logic. Each call produces a log line prefixed with `custom-js`, hostname, language id, and current request URI. Accepts any number of arguments of any type (they will be printed via `fmt.Sprintln`).
    ```javascript
    function render() {
        log("render start", "host", host, "lang", lang.Id, "params", JSON.stringify(params))
        const data = fetch("https://api.example.com/data").Json()
        log("fetch result", JSON.stringify(data))
        return data
    }
    ```
*   **Functions from `extensions/function-*.js`**: All functions defined in `extensions/function-{function_name}.js` files are also available in the global context.

### Examples of `custom routes` usage

#### Example 1: Returning a JSON response with a custom header

`config.toml`:
```toml
[routes.custom]
my_json_route = "/api/data"
```

`route-my_json_route.js`:
```javascript
function cacheKey() {
    return 'my_json_data';
}

function cacheTtl() {
    return 60; // Cache for 60 seconds
}

function prepare() {
    return {};
}

function render() {
    add_header('X-API-Version', '1.0');
    return {
        timestamp: new Date().toISOString(),
        items: [
            { id: 1, name: 'Item A' },
            { id: 2, name: 'Item B' }
        ]
    };
}
```

#### Example 2: Returning an HTML page with dynamic data and cookies

`config.toml`:
```toml
[routes.custom]
my_html_page = "/my-page/{name}"
```

`route-my_html_page.js`:
```javascript
function cacheKey() {
    return `my_html_page_${config.params.name}`;
}

function cacheTtl() {
    return 0; // Do not cache
}

function prepare() {
    // Get name from route parameters
    const userName = config.params.name;
    
    // Set a cookie
    set_cookie('last_visited_page', `/my-page/${userName}', 30); // Cookie for 30 days

    return {
        userName: userName,
        currentTime: new Date().toLocaleString(),
        browser: headers['User-Agent'] || 'Unknown'
    };
}

function render() {
    // Simply render the custom-my_html_page.twig template
    // All variables from prepare() will be available in the template
}
```

`templates/custom-my_html_page.twig`:
```twig
<!DOCTYPE html>
<html>
<head>
    <title>{{ pageTitle }}</title>
</head>
<body>
    <h1>Hello, {{ userName }}!</h1>
    <p>Current time: {{ currentTime }}</p>
    <p>Your browser: {{ browser }}</p>
    <p>Your IP: {{ ip }}</p>
    <p>Your Country: {{ country() }}</p>
</body>
</html>
```

#### Example 3: Performing a redirect to an external resource

`config.toml`:
```toml
[routes.custom]
external_redirect = "/go-external"
```

`route-external_redirect.js`:
```javascript
function cacheKey() {
    return 'external_redirect';
}

function cacheTtl() {
    return 300; // Cache redirect for 5 minutes
}

function prepare() {
    return {};
}

function render() {
    add_header('X-Redirect-By', 'Custom Route JS');
    return redirect('https://www.google.com', 302);
}
```

In `[params]` section you can override default querystring param names for some pages. The section should look like this:
```toml
[params] # Query params name override
content_slug = "slug"
category_slug = "category"
model_slug = "model"
model_id = "model_id"
channel_slug = "channel"
channel_id = "channel_id"
duration_gte = "duration_from"
duration_lt = "duration_to"
search_query = "q"
sort_by = "sort"
sort_by_views = "views"
sort_by_views_timeframe = "timeframe"
sort_by_duration = "duration"
sort_by_date = "date"
sort_by_rand = "rand"
page = "page"
nocache = "nocache"
# If you will modify below values you must modify them also in default main.ts
content_id = "id"
category_id = "cid"
count_redirect = "r" # param of out script with encoded redirect url
count_type = "t" # param of out script with type of click counting
count_type_category = "c" # content on category page click type
count_type_top_categories = "tca" # category on top categories page click type
count_type_top_content = "tc" # content on top content page click type
count_thumb_id = "tid" # thumb id of clicked content link
count_trade = "tr"  # redirect to trade script
```

In `[general]` section you can define some general options like this:
```toml
[general]
trade_url_template = "/ttt/o?url={{encoded_url}}" # trade script url template,
# can have {{encoded_url}} for url encoded redirect url or {{url}} as raw redirect url
multi_language = true # true if this site is multilingual
minify_html = false # if yes, html output from template will be minified (makes a little impact on server cpu usage)
pagination_max_rendered_links = 15 # Maximum rendered page links, default 10
models_per_page = 20 # Number of models per page on models page
models_min_content = 30 # Minimum number of content items a model must have to appear in models lists, fetches and sitemap. Models with a known count below it are hidden and get X-Robots-Tag: noindex, follow; unknown counts stay included (fail-open). If omitted, inherits from global [general].models_min_content; 0 disables the threshold for this site
categories_min_content = 5 # Site override of global [general].categories_min_content; 0 disables for this site
channels_min_content = 5 # Site override of global [general].channels_min_content; 0 disables for this site
content_related_amount = 20 # Number of related videos on content item page
fake_video_page = true # Show fake video page for video links
disable_categories_redirect = false # if true - redirect to category from top categories page based on referrer will be disabled.
api_url = "" # if set, it will override minion api url in global config
api_secret = "" # if set, it will override minion api secret in global config
toplist_thumb_formats = ["n", "m"] # thumb formats for toplist data given to trade scripts. Formats are tried in order, the first one present in the content is used; when none of them is present, the content's first format is used. If omitted, inherits from global [general].toplist_thumb_formats
languages_available = ["en", "ru"] # if set, it will override languages available for site limiting them to the list.
languages_available_in_sitemap = ["en", "ru"] # if set, it will override languages available for sitemap.xml limiting them to the list. If not set, languages available for sitemap.xml will be the same as languages available for site.
canonical_no_pagination = true # if omitted, inherits from global [general].canonical_no_pagination
frame_ancestors = ["*"] # frame ancestors for CSP (affects video embed page). If omitted, inherits from global [general].frame_ancestors
```

Model filtering uses one effective value: the site `[general].models_min_content` when set (including an explicit `0`), otherwise the global `[general].models_min_content`. The frontend resolves it centrally and sends `min_total` to the minion `models-list` API, so the models page, `get_models_list`, `{% fetch "models" %}` and the sitemap all share the same threshold. Cache keys include the effective threshold for rendered HTML, custom route caches, models fetches and the cached-search fast path, so a hot-reloaded site config applies without restarting the service or serving stale model lists. Model pages use the unfiltered `model_total` returned by the content API (not filtered result totals) to set `X-Robots-Tag: noindex, follow` when it is below the threshold; an unknown `model_total` stays indexable. Deploy and run minion migration 29 before enabling. The floor is fail-open: unknown model counts stay included/indexable pending the backend's lazy baseline, and an older backend without that migration does not apply it.

Category and channel thresholds (`categories_min_content`, `channels_min_content`) resolve the same way and are sent as `min_total` to minion `categories-list` / `channels-list`. The minion counts content per category/channel in the site's Elasticsearch index with one terms aggregation, caches it in memory for 60 minutes (stale-while-revalidate, first request waits), and refreshes single entries from exact totals of visited category/channel pages. The filter is applied before pagination, so totals and pages match the site. Unknown or incomplete counts disable the filter (fail-open). Category pages use the unfiltered first-page total and channel pages the total without extra filters to set `X-Robots-Tag: noindex, follow` below the threshold; filtered views stay indexable. Rendered HTML, fetch and sitemap caches include these thresholds. The top-categories page is not filtered. Independently of thresholds, category and channel `Total` values in lists and info objects are per-site counts when the minion knows them, otherwise the minion-wide count.

### Index listing exclusions (`[exclude]`)

A site TOML may define the same `[exclude]` sub-tables as the global config:

```toml
[exclude.top_content]     # top content page (CTR index)
categories = ["gay", "shemale"] # category slugs
tags = []                 # exact tags
custom = ["no_index"]     # keys of site boolean indexed custom fields; content where the field is true is excluded
[exclude.popular]         # popular page (/content sort=popular)
[exclude.category]        # category page popular listing (unfiltered category view)
[exclude.top_categories]  # top categories: excludes the categories themselves and their thumbnail videos
```

Each page type resolves independently: the site sub-table when present (an empty table explicitly disables exclusions for that page type), otherwise the global one. Non-empty exclusions are sent to the minion as `exclude=<json>` (`{"categories":[...],"tags":[...],"custom":[...]}`); empty exclusions send nothing. Requires an updated minion; older minions ignore the parameter. The category page never excludes its own category (the minion ignores it). CTR first pages are re-filtered and backfilled by the minion, so they stay full. Rendered HTML and listing data cache keys get an `:excl=<hash>` suffix only when exclusions are configured.

Template functions use the same defaults: `get_top_content` → `top_content`, `get_top_categories` → `top_categories`, `get_category_top` → `category`, `get_content` → none. Override per call with `"exclude_categories", "a,b"`, `"exclude_tags", "..."`, `"exclude_custom", "..."` (comma-separated; each replaces only its list, the other lists stay from the default) or disable with `"exclude", "none"`. Sitemap and toplist data are never filtered.

Models expose numeric `Total`: the known count for the current site, otherwise the minion-wide total. `Total` is never nullable. Optional `SiteTotal` contains only a trusted site count (including zero); do not use fallback `Total` for SEO decisions. These fields also exist on short models in content responses and model entries in Related.

To mark model links below the effective `models_min_content` threshold:

```django
<a href="{% link "model", slug=item.Slug, id=item.Id %}"{% if model_nofollow(item.SiteTotal) %} rel="nofollow"{% endif %}>{{ item.Title }}</a>
<span>{{ item.Total }}</span>
```

Unknown site counts and threshold `0` leave links followed. The shipped theme applies this to model cards, footer model links and Related model links. Custom themes must add the attribute explicitly: `{% link %}` only generates the URL. This does not replace the destination page's `X-Robots-Tag: noindex, follow`. Update minion before frontend; existing API/HTML caches need expiry or refresh to populate the new fields.

Categories and channels have the same helpers with their own thresholds: `category_nofollow(item.SiteTotal)` (`categories_min_content`) and `channel_nofollow(item.SiteTotal)` (`channels_min_content`). `SiteTotal` is set on category/channel list items, category and channel info, short categories in `content.Categories`, `content.Channel` and category/channel Related items; unknown counts leave links followed. Pass `SiteTotal`, not `Total`: the minion-wide fallback can be stale. Useful for links that do not come from already-filtered lists (video cards, content page taxonomies, top categories).

`/_toplist_data.json` returns `thumbs` for each item alongside the existing `thumb` and optional `hires_thumb`:

```json
"thumbs": [
  {"url": "https://thumbs.example.com/thumb-n.0.jpg", "width": 320, "height": 180},
  {"url": "https://thumbs.example.com/thumb-n.0@2x.jpg", "width": 640, "height": 360}
]
```

`thumbs` contains the selected frame in every available thumbnail format, in the order supplied by the API.
Retina formats include a separate `@2x` URL with doubled pixel dimensions. Sizes come from the API's thumbnail format metadata.
`toplist_thumb_formats` only selects `thumb` and `hires_thumb`; it does not restrict `thumbs`.
When no formats are available, `thumbs` is an empty array. Consumers can select a URL by `width` and `height`.
Existing cached responses may retain the previous shape for up to 30 minutes; use `?nocache=true` to refresh immediately.

The optional `?lang=` query selects the language for the returned items and their URLs. On multilingual sites only languages the site actually serves (see `languages_available`) are accepted; an unsupported or missing `lang` falls back to `default_language`. On single-language sites (`multi_language = false`) the default language is always used.
`content_data.url` uses the domain configured for the resolved language in `[language_domains]`, regardless of which host received the toplist request. Without a language-specific domain it uses the default language domain (or canonical domain), falling back to the request host when neither is configured. A `:dedicated` domain omits the language path prefix; an alias domain keeps the normal language route. Previously cached URLs may remain for up to 30 minutes; use `?lang=ru&nocache=true` to refresh immediately.

Language-specific domains for alternates and sitemap:
```toml
[language_domains]
en = "example.com"           # host only, without scheme
ru = "ru-example.com"        # regular additional domain for selected language/languages
tr = "tr.example.com:dedicated" # DEDICATED domain.
```
Notes:
- **Dedicated Domains (`:dedicated`)**:
    - When you add `:dedicated` suffix (e.g. `tr = "tr.example.com:dedicated"`), the system treats this domain as a completely separate site root for this language.
    - Content for this language will be served at the root `/` (e.g. `tr.example.com/video/1`) instead of `/tr/video/1`.
    - Canonical URLs and Sitemap links will be strictly absolute (`https://tr.example.com/...`) for this language.
    - The Sitemap Index (`/sitemap.xml`) on the main domain will link to the sitemap on the dedicated domain for this language (e.g. `https://tr.example.com/sitemap.xml?lang=tr`).
- Values should be hostnames (no scheme).
- Used by `alternate_url(lang)`, `{% alternates %}`, `{% sitemap_alternates %}` and `{% canonical %}` tags.

In `[javascript]` and `[css]` sections you can define options to build js and css for the site. Example:
```toml
[javascript]
entries = ["main.ts", "video.ts", "video-hosted.ts", "gallery.ts"] # main javascrypt/typescrypt source entry files to build the bundle/bundles
destination = "" # destination path relative to public path. If empty - destination path = public path.
minify = true # minify resulting javascript

[scss]
entries = ["main.scss"] # scss entries to build css
destination = "" # destination path relative to public. If empty - place result css in public with same name as entry
images_path = "images" # images resolution from this path relative to scss path
fonts_path = "fonts" # fonts resolution from this path relative to scss path
minify = true # minify resulting css
```
In `[sitemap]` section you can define some options for building the sitemap.xml. Example:
```toml
[sitemap]
route = "/sitemap.xml" # route for main sitemap.xml file, if empty - sitemap will not be generated. Default - /sitemap.xml
additional_links = ["/somelink", "/someotherlink"] # additional links to add to sitemap. By default, sitemap will be generated for main links, top categories, top models, top channels, top searches and last videos.
max_links = 100 # max links in one sitemap file
categories_amount = 100 # num top categories links to place in sitemap
models_amount = 100 # num top models links to place in sitemap
channels_amount = 100 # num top channels links to place in sitemap
searches_amount = 100 # num top searches links to place in sitemap
last_videos_amount = 500 # num last videos links to place in sitemap
static_pages_amount = 100 # num static page links to place in sitemap. Set 0 to disable static pages in sitemap.
# for all these categories_amount, models_amount, static_pages_amount, etc.. if you set to 0, these links will not be added to sitemap.
```
When `models_min_content` is enabled, the models sitemap contains only models that pass the threshold. Its page count, and the number of models sitemaps listed in the sitemap index, are based on the actual filtered model list rather than `models_amount`, so no empty trailing sitemap pages are emitted.

In `[custom]` section you can define some custom options, which will be available in templates as config.Custom.your_option. Example:
```toml
[custom] # Some custom configuration options available in template as config.Custom.your_option
site_title = "Common site"
ttt_in_uri = "/ttt/in"
thumb_rotate_delay = "1500"
ttt_secret = "some secret"
ttt_tds_uri = "/ttt/tds"

vast_url = "https://syndication.realsrv.com/splash.php?idzone=4232570"
cdn_salt = "JsjdIyu872@jkshHHsl;"
default_video_format = "main" # default format for hosted video.
default_gallery_format = "main" #default format for picture gallery
```
In `[cache_timeouts]` section you can define cache timeouts for different pages. It will override default cache timeouts from `[internal]` section.
Example:
```toml
[cache_timeouts]
content_item = "1 hour"
static_page = "1 hour"
static_pages = "1 hour"
static_pages_pagination = "1 hour"
search = "1 hour"
search_pagination = "1 hour"
```

## Site templates

In templates path you can define site templates with [django](https://django.readthedocs.io/en/1.7.x/topics/templates.html)-like syntax. Actually [pongo2](https://github.com/flosch/pongo2) go library is used. 
Template names:
* `404.twig` - for 404 errors; also used with HTTP 410 for content explicitly marked deleted by the minion. Unknown content remains HTTP 404. Existing positive page/API cache lifetimes still apply before a deletion is observed.
* `500.twig` - for server errors
* `category.twig` - for category page
* `channel.twig` - for channel page
* `content-item` - for page showing content item (video or gallery)
* `static-page.twig` - for a single static page, served by `static_page` route (default `/blog-page/{slug}`)
* `static-pages.twig` - for static pages list, served by `static_pages` / `static_pages_pagination` routes (default `/blog-pages`, `/blog-pages/{page}`)
* `fake-player.twig` - if `fake_video_page` config option is true this template will serve fake video page for content of type `video-link`, which should show fake video with link to actual video on other site.
* `long.twig` - for video sorted by duration
* `model.twig` - for model page (content belongs to particular model)
* `models.twig` - for models listing page
* `new.twig` - for content sorted by date
* `popular.twig` - for content sorted by views
* `search.twig` - for content containing some query
* `top-categories.twig` - for top categories page (categories sorted by CTR)
* `top-content.twig` - for top content page (content sorted by CTR)
* `video-embed` - for video embed page for hosted video
* `sitemap-video` - node template for video URLs inside `sitemap.xml`. The handler wraps it into `<urlset>` and appends namespaces.
For custom routes you can create `custom-{route_name}.twig` files.
We recommend to place some other template files, which can contains some common macros, in separate directory `common`. You can include templates and macros from this directory.

## Pre-hooks (`extensions/prehook-*.js`) {#prehooks}

A prehook runs **before** the normal route handler (and therefore before the page cache). It has the same JavaScript helpers as a custom route (`require_pow`, `is_se_bot`, `is_ai_bot`, `is_monitoring_bot`, `is_infrastructure_bot`, `cookies`, `headers`, `fetch`, `cache`, `redirect`, `custom_send`, `add_header`, `set_cookie`, `trade_gate`, site `function-*.js` files) but **no template and no cache**.

File naming:

* `extensions/prehook-content_item.js` is attached to the `content_item` route.
* Optional `routes()` attaches one file to several routes:

```javascript
function routes() { return ["content_item", "category", "model"] }

function render() {
    var pending = require_pow({bits: 25, ttl: 0})
    if (pending) return pending // 403 solver page; do not fall through
    // return nothing / false / null — continue to the normal handler
}
```

`render()` contract:

* `undefined` / `null` / `false` / no return — pass through to the handler.
* string / bytes — send as the response body (status 200 unless you also used `custom_send`).
* `custom_send(body, "status", 403, "Header", "value")` — full control of status and headers.
* `redirect(url, code)` / JSON object / array — same as a custom route.
* `return ""` after `add_header("X-Accel-Redirect", ...)` is a stop, not a pass-through.

A broken script or a missing file fails open (the page still renders). Search is **not** auto-gated — put `prehook-search.js` if you want PoW on queries. Internal endpoints (`/_sp_verify`, static files, `/c`, sitemap, robots) are not wrapped.

Standard route names: `content_item`, `category`, `top_categories`, `top_content`, `model`, `channel`, `new`, `long`, `popular`, `models`, `static_page`, `static_pages`, `search`, `fake_player`, `video_embed`, `dmca`, plus any custom route name.

## Available special tags in templates

Among standard [django template tags](https://django.readthedocs.io/en/1.7.x/topics/templates.html#tags) Totaltube frontend templates can have special tags: 

#### `{% fetch %}...{% endfetch %}`
this tag can be used to fetch some data from Totaltube "minion" service or from any other server in Internet. First argument of this tag is site URL from where to fetch data or special words to fetch some data from Totaltube "minion". After this string argument can be added comma separated additional named params in format `name = val`. Common params for fetching from URL:
* `cache` - set cache timeout in seconds. If not set, no caching of this request will be performed, but additional caching of full template output can take place.
* `header` - set http request header in format `Header-Name: header_value`. You can add several `header` params to add several headers. This param is for fetching from URL only.
* `timeout` - set http request timeout in human-readable format, like "30 seconds"
* `method` - set http method if you fetch from URL.
* `raw` - is set to true, response from URL will be raw string, no JSON unmarshalling. By default, if response is JSON, `fetch_response` variable inside `fetch` tag will contain object with JSON data.
* all other unknown params will be treated as querystring params appended to URL for `GET` and `DELETE` requests and as JSON or form data for `POST` and `PUT` requests. If you need to send form data, add `header` param with value `"Content-Type: application/x-www-form-urlencoded;charset=UTF-8"`. If you need to add querystring or JSON/form params with same names as mentioned params, just add `arg_` prefix to these params (i.e. `arg_cache = "some-value"`)

Example of `fetch` tag with fetching some data from URL:
```django
{# for example, this API returns JSON with origin param set to requester IP address #}
{% fetch "http://httpbin.org/ip", header = "Accept: application/json", timeout = "5 seconds", cache = 60 %}
    {# the response data will be inside var fetch_response #}
    {{ fetch_response.origin }} {# here template will output your server IP address #}
{% endfetch %}
```

First argument can be not URL, but special word to fetch some data from Totaltube "minion". These words are: 
* `"content"`: fetch some content from minion. Available params:
  * `cache` - cache timeout in seconds. 
  * `category_slug` - slug of category to which content belongs
  * `category_id` - numeric id of category to which content belongs
  * `channel_slug` - slug of content channel
  * `channel_id` - numeric id of content channel
  * `model_slug` - slug of model which appears on this content
  * `model_id` - numeric id of model which appears on this content
  * `tag` - filter content by this tag
  * `duration_gte` - filter content by duration greater or equal than this (in seconds)
  * `duration_lt` - filter content by duration less than this (in seconds)
  * `amount` - amount of content to fetch (on one page), default 100.
  * `page` - page number to fetch from 1. Default 1.
  * `lang` - language to fetch content for. Default - current requested page language or "en".
  * `sort` - sort order. Can be `"popular"` (by ctrs desc), `"views"` (by views desc), `"dated"` (by content date desc), `"duration"` (by duration desc), `"rand"` (random), `"rand1"` (random without supporting pagination - more fast).
  * `timeframe` - timeframe для сортировки по `"views"` ("all", "hour" или "month"). По умолчанию "month". 
  
  result content will be in variable `fetched_content`. The type of variable is [ContentResults](Types.md#contentresults). Example of `fetch` tag to fetch content:
  ```django
  {% fetch "content", sort = "rand1", cache = 30, amount = 20 %}
  {% for item in fetched_content.Items %}
    ...
  {% endfor %}
  {% endfetch %}
  ```
* `"static_pages"`: fetch static pages from minion API. Available params:
  * `cache` - cache timeout in seconds.
  * `lang` - language to fetch static pages for. Default - current requested page language or "en".
  * `amount` - amount of static pages to fetch on one page. Default 100.
  * `page` - page number to fetch from 1. Default 1.
  * `sort` - sort order, for example `"dated"`.
  * `timeframe` - timeframe for sort modes that support it.
  * `search_query` - search static pages by text.

  Result data will be in variable `static_pages`. The type is [ContentResults](Types.md#contentresults) with items of type [ContentResult](Types.md#contentresult). Example:
  ```django
  {% fetch "static_pages", amount = 10, page = 1, sort = "dated", cache = 300 %}
    {% for item in static_pages.Items %}
      <a href="{% link "static_page", slug = item.Slug, id = item.Id %}">{{ item.Title }}</a>
    {% endfor %}
  {% endfetch %}
  ```
* `"categories"`: fetch categories from minion API. Available params:
  * `cache` - cache timeout in seconds.
  * `lang` - language to fetch categories for. Default - current requested page language or "en".
  * `amount` - amount of categories to fetch (on one page), default 100.
  * `page` - page number to fetch from 1. Default 1.
  * `sort` - sort order. Can be `"popular"` (by ctrs desc), `"title"` (by title asc), `"total"` (by total content in category desc)
  
  result data will be in variable `categories`. The type of variable is [CategoryResults](Types.md#categoryresults). Example of `fetch` tag to fetch categories: 
  ```django
  {% fetch "categories", sort = "popular", cache = 300, amount = 200 %}
  {% sort categories.Items, type = "title" %}
  {% for item in categories.Items %}
    ...
  {% endfor %}
  {% endfetch %}
  ```
* `"models"`: fetch models from minion API. Available params:
  * `cache` - cache timeout in seconds. 
  * `lang` - language to fetch models for. Default - current requested page language or "en".
  * `amount` - amount of models to fetch (on one page), default 100.
  * `page` - page number to fetch from 1. Default 1.
  * `sort` - sort order. Can be `"popular"` (by ctrs desc), `"title"` (by title asc), `"total"` (by total content with this model)

  result data will be in variable `models`. The type of variable is [ModelResults](Types.md#modelresults). Example of `fetch` tag to fetch models:
  ```django
  {% fetch "models", sort = "popular", cache = 300, amount = 200 %}
  {% sort models.Items, type = "title" %}
  {% for item in models.Items %}
    ...
  {% endfor %}
  {% endfetch %}
  ```
* `"channels"`: fetch channels from minion API. Available params:
  * `cache` - cache timeout in seconds.
  * `lang` - language to fetch channels for. Default - current requested page language or "en".
  * `amount` - amount of channels to fetch (on one page), default 100.
  * `page` - page number to fetch from 1. Default 1.
  * `sort` - sort order. Can be `"popular"` (by views desc), `"title"` (by title asc), `"total"` (by total content in this channel) 

  result data will be in variable `channels`. The type of variable is [ChannelResults](Types.md#channelresults). Example of `fetch` tag to fetch channels:
  ```django
  {% fetch "channels", sort = "popular", cache = 300, amount = 50 %}
  {% sort channels.Items, type = "title" %}
  {% for item in channels.Items %}
    ...
  {% endfor %}
  {% endfetch %}
  ```
* `"searches"`: fetch search queries of surfers on your site. Available params:
  * `cache` - cache timeout in seconds.
  * `lang` - language to fetch search queries for. Default - current requested page language or "en".
  * `amount` - max amount of search queries to fetch. Default 100.
  * `sort` - sort order. Can be `"popular"` (by number of searches with same query) and `"random"`
  * `min_searches` - filter results by minimum number of searches of same query. Default - 1.

  result data will be in variable `searches`. This is array of [TopSearch](Types.md#topsearch) objects.
Example of `fetch` tag to fetch searches:
  ```django
  {% fetch "searches", amount = 40, page = 1, sort = "rand", cache = 300, min_searches = 1 %}
    {# inside this tag they will be available with variable name searches #}
    <h3 class="list-title"><i class="icon-search padded"></i>{{ translate('Trends') }}</h3>
      <ul class="list">
      {% for item in searches %}
        <li>
          <a href="{% link "search", query = item.Message %}">{{ item.Message | capfirst }}</a>
            <span class="total" data-number="{{ item.Searches }}">{{ item.Searches }}</span>
        </li>
      {% endfor %}
      </ul>
  {% endfetch %}
  ```

#### `{% link %}`
this tag is used to generate link to some site page, based on route settings in `config.toml` of the site. It just outputs this link, or can save it to specified variable (param `as`). First argument of this tag is the name of the route, which defined in `[routes]` section of `config.toml`, or `"custom.{custom_route_name}"` for custom route, or `"current"` for current page route. Other possible named parameters:
* `as` - do not write the link, but save it to variable instead. Variable name is the value of this param.
* `out` - boolean param. If true, link will go via out script to count the click to content or category (for CTR counting). Default false.
* `with_trade` - boolean param. If true, link will go via trade script.
* `full_url` - boolean param. If true, link will be generated as full url, with https://your-domain/ prefix. Default false.
* `category`, `model`, `channel` - on the matching taxonomy route, accepts a full or short taxonomy object (value or pointer) and selects its slug for the target `lang`, e.g. `{% link "category", category=item, lang="ru" %}`. Current/alternate/canonical links and sitemap use the same selection automatically. Existing `slug=item.Slug` calls remain supported; use the object when linking to another language.
* All other params will be treated as route named params or additional querystring params. If querystring params are with same names as in `[params]` section of `config.toml`, they will be replaced with corresponding values. 

Examples of `link` tag:
```django
<a href="{% link "search", query = "some query" %}">Link to search page to find some query</a>
<a href="{% link "model", slug = "eva" %}">Link to model with slug eva</a>
<a href="{% link "static_page", slug = "about-us" %}">Link to static page</a>
<a href="{% link "category", slug = "red", out = true, with_trade = true %}">Link to category red with click count and via trade script</a>
```

#### `{% sort %}`
this tag is used to sort arrays of [categories](Types.md#categoryresult), [models](Types.md#modelresult) and [channels](Types.md#channelresult) by title or total content. First argument is what to sort, and another one can be `type` - type of sort - `"title"`, `"total"`, `"total_asc"` or `"total_desc"`. Example:
```django
{% fetch "categories", amount = 200, page = 1, sort = "popular", cache = 300 %}
{% sort categories.Items, type = "title" %}
{# now categories.Items sorted by title #}
...
{% endfetch %}
```

#### `{% alternate %}`
this tag outputs alternate page link for given language for current page (for multilingual sites). Search page doesn't have alternate. Language id is the only argument of this tag. Example:
```django
{% for lang in languages %}
  <li>
    <a hreflang="{{ lang.Id }}" href="{% alternate lang.Id %}"
      data-lang="{{ lang.Id }}">
      <img src="{{ static("flags/", lang.Country, ".png") }}"
        loading="lazy">
      {{ lang.Native | capfirst }}
    </a>
  </li>
{% endfor %}
```

#### `{% alternates %}`
this tag outputs `<link rel="alternate">` tags for all languages for current page. Useful to put it in `<head>` section of your site. It has no params. Example:
```django
<head>
{% alternates %}
...
</head>
```
For sitemaps use `{% sitemap_alternates %}`.

#### `{% sitemap_alternates %}`
this tag outputs `<xhtml:link rel="alternate" ... />` tags for all languages for sitemap entries. Intended for use inside `sitemap-video` template when generating video URLs in `sitemap.xml`.

Notes:
- Works only for multilingual sites.
- Requires `content_item` variable in context (provided by `sitemap-video`).
- Uses `languages_available_in_sitemap` (if defined) and respects `language_domains` for absolute URLs.
- Outputs links for default language, `x-default`, and all other languages.

Example (inside `sitemap-video` template):
```django
<url>
  <loc>{% link 'content_item', slug=content_item.Slug, id=content_item.Id, categories=content_item.Categories, as='loc' %}{{ loc }}</loc>
  {% sitemap_alternates %}
</url>
```
Tip: You can also build links individually with `alternate_url(lang)`.

#### `{% canonical %}`
this tag outputs `<link rel="canonical">` tag for current page. Useful to put it in `<head>` section of your site. It has no params. Example:
```django
<head>
{% canonical %}
...
</head>
```

#### `{% prevnext %}`
this tag outputs `<link rel="prev">` and `<link rel="next">` tags for current page if it has pagination. Useful to put it in `<head>` section of your site. It has no params. Example:
```django
<head>
{% prevnext %}
...
</head>
```

#### `{% page_link %}`
this tag outputs link to current route with another page parameter for pagination. The only argument is the page number. Example:
```django
 <a href="{% page_link 2 %}">Link to page 2</a>
```

#### `{% cdata %}...{% endcdata %}`
this tag wraps content into a CDATA block. Use it in XML templates when raw text can contain characters that would otherwise break XML.

#### `{% repeat %}`
this tag generates array with same value with given size and saves it as variable of given name. Example:
```django
{% repeat "test", amount = 100, as = "test_array" %}
{% for item in test_array %}
{{ item }}
{% endfor %}
{# this will output word "test" 100 times #}
```

#### `{% dilute %}`
this tag is used to dilute some elements from one array to another array in random order. It is useful if you want, for example, output content thumbs, but to show between them toplist banners or native ads in random order. First argument is what array to dilute (original), second is the array with which to dilute (donor). Other params:
* `as` - name of variable where to save diluted array. Required.
* `from` - index of original array to start dilute from (zero based, including). Default: 0. It is the index from which in result array can appear elements from donor array.
* `to` - index of original array to end dilute to (zero based, not including). Default: length of original array.
* `max` - maximum elements from donor to dilute.

Example of using `dilute` tag:
```django
{# this code outputs thumbs with some ads and toplist items between them in random order #}
{% set toplist = fetch_toplist("", 8, true) %}
{% repeat "ad", amount = 4, as = ads_list %}
{% dilute content.Items, ads_list, from = 0, to = 50, as = items %}
{% dilute items, toplist.items, from = 0, to = 30, as = items %}
{% for item in items %}
    {% if item == "ad" %}
        {{ show_ad("native1", forloop.Counter, false) }}
    {% elif item.trader.domain %}
        {{ show_toplist_thumb(item, toplist, false) }}
    {% else %}
        {{ show_content(item) }}
    {% endif %}
{% endfor %}
```

#### `{% dynamic %}`
this tag is used to bypass cache for some expression. The arguments of this tag is any expression which can be used inside `{{ }}` brackets in django template. Usually it should be some custom function or macro. This expression will be evaluated on each request, without cache. Example:
```django
{# this will insert Total Traffic Trader js code and count In. insert_ttt is defined in extensions/function-insert_ttt.js of example site template #}
{% dynamic insert_ttt() | safe %} 
```
Also, special case is to use `include` keyword, followed by string with template name to include. In this case, this template name will be evaluated on each request (no cache) with any function calls inside. Template must be in `templates` path, no sub-paths. Example:
```django
{# this will insert contents of template custom-dynamic-insert.twig evaluated on each request #}
{% dynamic include "custom-dynamic-insert.twig" %}
```

Internally the tag stores its expression in the cached HTML as `<data class="_dynamic" value="short|inner">signature:base64</data>`. The signature is an HMAC of the payload under the frontend secret; on every request `InsertDynamic` verifies it and silently drops unsigned or forged markers. Hand-written or legacy unsigned `_dynamic` markers are therefore no longer executed — always use the `{% dynamic %}` tag (or `site.SignDynamicPayload` for custom tooling).

## Functions, available in templates and custom functions.

Besides standard django functions, templates can use some additional:
* `flate` - flate compression of raw data in bytes. Result is bytes.
* `deflate` - flate decompression of raw data in bytes. Result is bytes.
* `gzip` - gzip compression of raw data in bytes. Result is bytes.
* `ungzip` - gzip decompression of raw data in bytes. Result is bytes.
* `zip` - zip compression of raw data in bytes. Result is bytes.
* `unzip` - zip decompression of raw data in bytes. Result is bytes.
* `base64` - base64 compression of raw data in bytes. Result is string.
* `sha1` - sha1 hash of string. Result is hex-encoded string.
* `sha1_raw` - sha1 hash of string. Result is raw bytes.
* `md5` - md5 hash of string. Result is hex-encoded string.
* `md5_raw` - md5 hash of string. Result is raw bytes.
* `md4` - md4 hash of string. Result is hex-encoded string.
* `md4_raw` - md4 hash of string. Result is raw bytes.
* `sha256` - sha256 hash of string. Result is hex-encoded string.
* `sha256_raw` - sha256 hash of string. Result is raw bytes.
* `sha512` - sha512 hash of string. Result is hex-encoded string.
* `sha512_raw` - sha512 hash of string. Result is raw bytes.
* `time8601` - takes time as parameter and returns time, formatted with 8601 standard (`"2006-01-02T15:04:05"`)
* `duration8601` - takes duration as seconds or ContentDuration and returns duration formatted with 8601 standard.
* `translate` - takes string as text to translate and translates it to the language of current request. The translation type is `page-text`. 
It's deferred translate, so if the text is not translated yet, it will show untranslated text and will queue text translation.
* `translate_title` - same as `translate`, but translation type is `content-title`.
* `translate_description` - same as `translate`, but translation type is `content-description`.
* `translate_query` - same as `translate`, but translation type is `query` (for translating search queries).
* `static` - makes link to static content with additional parameter, preventing caching of changed static file. Example:
```django
<link type="text/css" rel="stylesheet" href="{{ static("main.css") }}">
```
* `len` - counts len of array
* `time_ago` - takes time as input and outputs date in format time ago (i.e. "5 days ago") localized to current request language.
* `pagination` - outputs array of pagination links info for current route. Each element of this array contains params Type ("prev" for prev link, "next" for next link, "ellipsis" for ellipsis, "page" for page link), State ("default" or "disabled"), Page (page number). Example of using `pagination` function:
```django
<ul class="pagination">
    {% for item in pagination() %}
        {% if item.Type == "prev" %}
            <li class="{{ item.State }}">
                {% if item.State == "disabled" %}
                    <i class="icon-circle-left"></i>
                {% else %}
                    <a href="{% page_link item.Page %}"><i class="icon-circle-left"></i></a>
                {% endif %}
            </li>
        {% endif %}
        {% if item.Type == "next" %}
            <li{% if item.State != "default" %} class="{{ item.State }}"{% endif %}>
                {% if item.State == "disabled" %}
                    <i class="icon-circle-right"></i>
                {% else %}
                    <a href="{% page_link item.Page %}"><i class="icon-circle-right"></i></a>
                {% endif %}
            </li>
        {% endif %}
        {% if item.Type == "ellipsis" %}
            <li>
                ...
            </li>
        {% endif %}
        {% if item.Type == "page" %}
            <li{% if item.State != "default" %} class="{{ item.State }}"{% endif %}>
                <a href="{% page_link item.Page %}" data-number="{{ item.Page }}">{{ item.Page }}</a>
            </li>
        {% endif %}
    {% endfor %}
</ul>
```
* `parse_iframe` - parses code with iframe and returns object with fields Src (iframe src), Width (iframe width) and Height (iframe height)
* `set_cookie` - function will set cookie. First param is the name of cookie, second - value, third - expire as time or duration. This function is useful only in dynamic context (no cache), so it must be used in macro or in custom function in conclusion with `{% dynamic %}` tag.
* `set_var` - takes variable name and value and saves it in current request context, so it can be used later in another custom function or in template. Example: `set_var("var_name", "var_value")`
* `get_var` - returns value saved with `set_var` function. Example: `{{ get_var("var_name") }}`
* `get_content` - function to get content. It accepts variable amount of params as pairs where first is param name and second is param value. Possible param names are
`"lang"`, `"page"`, `"amount"`, `"category_id"`, `"category_slug"`, `"channel_id"`, `"channel_slug"`, `"model_id"`, `"model_slug"`, `"related_message"`, `"sort"`, `"timeframe"`, `"tag"`, `"duration_gte"`, `"duration_lt"`, `"search_query"`. The meaning of params is the same as in `{% fetch "content" %}` tag. Example:
```django
{# get some random content #}
{% set content = get_content("sort", "rand1", "amount", 10) %}
{% for item in content.Items %}
...
{% endfor %}
```
* `get_top_content` - function to get top content sorted by CTR. It accepts variable amount of params as pairs where first is param name and second is param value. Common params are `"lang"` and `"page"`. Result is of type [ContentResults](Types.md#contentresults).
* `get_top_categories` - function to get top categories sorted by CTR. It accepts variable amount of params as pairs where first is param name and second is param value. Common params are `"lang"` and `"page"`. Result is of type [CategoryResults](Types.md#categoryresults).
* `get_content_item` - function to get one content item. It accepts variable amount of params as pairs where first is param name and second is param value. Possible param names are:
  * `"lang"` - language of content item, defaults to current page language.
  * `"id"` - id of content. Either `id` or `slug` is required.
  * `"slug"` - slug of content. Either `id` or `slug` is required.
  * `"related_amount"` - amount of related content to get.
  * `"orfl"` - omit related content for `"video-link"` items.
  * `"group_id"` - country group id override.
  * `"cache"` - cache timeout in human-readable format, for example `"10 minutes"`.
  The result is of type [ContentItemResult](Types.md#contentitemresult).
* `get_static_page` - function to get one static page. It accepts variable amount of params as pairs where first is param name and second is param value. Possible param names are:
  * `"lang"` - language of static page, defaults to current page language.
  * `"id"` - id of static page. Either `id` or `slug` is required.
  * `"slug"` - slug of static page. Either `id` or `slug` is required.
  * `"group_id"` - country group id override.
  * `"cache"` - cache timeout in seconds.
  The result is of type [ContentItemResult](Types.md#contentitemresult) with `Type == "static-page"`.
* `get_static_pages` - function to get a paginated list of static pages. Possible params are `"lang"`, `"page"`, `"amount"`, `"sort"`, `"timeframe"`, `"search_query"` and `"group_id"`. Result is of type [ContentResults](Types.md#contentresults).
* `get_models_list` - function to get models list. Possible params are `"lang"`, `"page"`, `"amount"`, `"sort"` (`"title"`, `"total"`, `"popular"`) and `"search_query"`. Result is of type [ModelResults](Types.md#modelresults).
* `get_categories_list` - function to get categories list. Possible params are `"lang"`, `"page"`, `"amount"`, and `"sort"` (`"title"`, `"total"`, `"popular"`). Result is of type [CategoryResults](Types.md#categoryresults).
* `get_channels_list` - function to get channels list. Possible params are `"lang"`, `"page"`, `"amount"`, and `"sort"` (`"title"`, `"total"`, `"popular"`). Result is of type [ChannelResults](Types.md#channelresults).
* `get_category_top` - function to get top content in category. Possible params are `"lang"`, `"page"`, `"category_id"` and `"category_slug"`. Either `category_id` or `category_slug` is required. Result is of type [ContentResults](Types.md#contentresults).
* `get_category` - function to get category info. Common params are `"lang"`, `"id"` and `"slug"`.
* `get_model` - function to get model info. Common params are `"lang"`, `"id"` and `"slug"`.
* `get_top_searches` - function to get top searches. Possible params are `"lang"` and `"amount"`. Result is array of [TopSearch](Types.md#topsearch).
* `get_random_searches` - function to get random searches. Possible params are `"lang"`, `"amount"` and `"min_searches"`. Result is array of [TopSearch](Types.md#topsearch).
* `xor_id` - returns ID xor-transformed with configured route xor key, if the key is enabled.
* `add_random_content` - function to add random content to fetched content items. First argument is array of [content items](Types.md#contentresult), second argument is desired final amount. Result is array of [ContentResult](Types.md#contentresult).
* `merge` - function to merge two arrays into one by appending second array to the first.
* `link` - function to get URL to some site page or to any external page with passed params. Same as [`{% link %}`](#-link-) tag. First argument is the route name or any external URL. All other parameters - is pairs of key/value for route params and querystring params. Absolutely the same as with [`{% link %}`](#-link-) tag. And special params are `out` as `true` - to generate link to count ctr, `with_trade` as `true` to generate link to trade with redirection to desired page and `full_url` as `true` to generate full absolute url. Examples of using `link`:
```javascript
const url = link("content", 
  "slug", "some-content-slug", 
  "id", 12345, 
  "category", "some-category", 
  "with_trade", true,
  "full_url", true,
)
```
* `alternate_url` - returns absolute alternate URL for the given language code.
  - Respects `language_domains` for language-specific hostnames.
  - For `search` pages returns the root URL for the target language.
  - In `sitemap-video` context builds URL to the `content_item` in target language.

  Examples:
  ```django
  {# in HTML pages #}
  <link rel="alternate" hreflang="ru" href="{{ alternate_url('ru') }}">

  {# in sitemap-video template #}
  <xhtml:link rel="alternate" hreflang="tr" href="{{ alternate_url('tr') }}" />
  ```
* `parse_ua` - function to parse user_agent (of current surfer or provided as first parameter) and return object with these properties: `URL`: url of bot, `Name`: name of browser/bot, `Version`: version of browser/bot, `OS`: name of OS, `OSVersion`: version of OS, `Device`: name of device, `Mobile`: true if mobile device, `Tablet`: true if tablet device, `Desktop`: true if desktop device, `Bot`: true if bot. Example:
```javascript
const ua = parse_ua()
if (ua.Mobile) {
  console.log("Surfer is on mobile device")
}
```

## Variables, available in template files and custom functions.

* `now` - holds current time
* `cookies` - object with surfer's cookies with field name as cookie name and field value as cookie value. Useful only with `{% dynamic %}` tag.
* `headers` - object with surfer request headers. Useful only with `{% dynamic %}` tag.
* `page_template` - page template name (`"top-categories"`, `"category"`, `"model"`, `"channel"`, `"top-content"`, `"popular"`, `"new"`, `"long"`, `"search"`, `"models"`, `"content-item"`, `"static-page"`, `"static-pages"`, `"fake-player"`, `"video-embed"` or custom template name).
* `lang` - holds current page language information as [Language](Types.md#language) type.
* `ip` holds IP of surfer. Useful only with `{% dynamic %}` tag.
* `uri` holds current page URI.
* `user_agent` holds current user agent. Useful only with `{% dynamic %}` tag.
* `nocache` boolean, if true - page is requested with nocache param.
* `languages` - array of available languages, presented as Language struct, described above in `lang` variable.
* `page` - current page number.
* `host` - hostname of your site.
* `params` - object with route params.
* `query` - object with querystring params.
* `querystring` - raw querystring.
* `canonical_query` - current page canonical querystring parameters
* `config` - site configuration options. Field names are the same as in `config.toml`, but CamelCased except custom route names and custom variable names.
* `country_group` - holds the [country group](Types.md#countrygroup) of current surder. Useful only with `{% dynamic %}` tag.
* `country_group_id` - holds the country group id of current surder. Useful only with `{% dynamic %}` tag.
* `global_config` - global configuration options (in root `global-config.toml`). Field names are the same as in `config.toml`, but CamelCased.
* `route` - current route value
* `log(...args)` - function for writing debug messages to server log. Produces a log line prefixed with `custom-js`, hostname, language id, and current request URI. Example: `{{ log("template rendered", lang.Id) }}`

## Special variables, available in different template files.

In some template files there are additional variables available.
* `500.twig`:
  * `error` string - contains server error message.
* `category.twig`:
  * `category` - [requested category info](Types.md#categoryresult).
  * `content` - [ContentResults](Types.md#contentresults) for content in this category.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ContentResults](Types.md#contentresults) type.
* `channel.twig`:
  * `channel` - [requested channel info](Types.md#channelresult).
  * `content` - [ContentResults](Types.md#contentresults) for content in this channel.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ContentResults](Types.md#contentresults) type.
* `model.twig`:
  * `model` - [requested model info](Types.md#modelresult).
  * `content` - [ContentResults](Types.md#contentresults) for content with this model.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ContentResults](Types.md#contentresults) type.
* `content-item.twig`:
  * `content_item` - [requested content item](Types.md#contentitemresult).
  * `related` - array of [ContentResult](Types.md#contentresult) with related content.
* `static-page.twig`:
  * `static_page` - [requested static page](Types.md#contentitemresult). Static pages use content type `"static-page"` and may contain `CoverURL`, `Content`, and `Attachments`.
* `static-pages.twig`:
  * `static_pages` - [ContentResults](Types.md#contentresults) with static pages.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ContentResults](Types.md#contentresults) type.
* `fake-player.twig`:
  * `content_item` - [requested video-link content info](Types.md#contentitemresult).
  * `related` - array of [ContentResult](Types.md#contentresult) with related content.
* `long.twig`:
  * `content` - [ContentResults](Types.md#contentresults) with content sorted by duration desc.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ContentResults](Types.md#contentresults) type.
* `models.twig`:
  * `content` - [ModelResults](Types.md#modelresults) with requested models.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ModelResults](Types.md#modelresults) type.
* `new.twig`:
  * `content` - [ContentResults](Types.md#contentresults) with content sorted by dated desc.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ContentResults](Types.md#contentresults) type.
* `popular.twig`:
  * `content` - [ContentResults](Types.md#contentresults) with content sorted by monthly views desc.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ContentResults](Types.md#contentresults) type.
* `search.twig`:
  * `search_query` - string with requested search query
  * `content` - [ContentResults](Types.md#contentresults) with content containing search query.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ContentResults](Types.md#contentresults) type.
* `top-categories.twig`:
  * `top_categories` - [CategoryResults](Types.md#categoryresults) with top categories by CTR.
  * `total`, `from`, `to`, `page`, `pages` - fields from [CategoryResults](Types.md#categoryresults) type.
* `top-content.twig`:
  * `content` - [ContentResults](Types.md#contentresults) with content sorted by CTR.
  * `total`, `from`, `to`, `page`, `pages` - fields from [ContentResults](Types.md#contentresults) type.
* `video-embed.twig`:
  * `content_item` - [requested content item](Types.md#contentitemresult).
  * `related` - array of [ContentResult](Types.md#contentresult) with related content.

## Custom functions
You can write custom functions in javascript, which will be available in template files. Custom functions need to be located in 
`extensions/function-{function_name}.js` files. Example site has already some custom functions to inspect. In custom function you can use any functions and variables above, which available in template files. And also some other:
* `faker` - this variable is the instance of faker library and contains helper methods for generating stub values in development environment.
* `log(...args)` - writes a debug message to the server log. Each call produces a log line prefixed with `custom-js`, hostname, language id, and current request URI. Accepts any number of arguments of any type. Example: `log("myFunc called with", arg1, arg2)`
* `cache(cacheKey string, timeout string, recreate func())` - this function can be used to fetch some string content with caching. Function accepts 3 parameters. First is the cache key (string), 
second - timeout duration in human readable format like `"1 hour"`, third is the function which will do cache recreating, this function must return string. 
* `fetch(url string)` - this function can be used to fetch data from any URL. It has chaining style. `fetch()` initializes with URL of your choice as first argument and 
returns `fetchRequest` object with these methods:
  * `WithMethod(method string)` - adds request method (`GET`, `POST`, `PUT` etc) and returns updated `fetchRequest` object.
  * `WithUrl(url string)` - rewrite url on initialization and returns updated `fetchRequest` object.
  * `WithHeader(headerName string, headerValue string)` - adds header to request and returns updated `fetchRequest` object.
  * `WithHeaders(headers object)` - adds headers as object with names as field names and values as field values and returns updated `fetchRequest` object.
  * `WithQueryParam(paramName string, paramValue string)` - adds querystring param to URL and returns updated `fetchRequest` object.
  * `WithQueryString(querystring string)` - sets raw querystring for URL and returns updated `fetchRequest` object.
  * `WithRawData(data []byte)` - sets raw body data for POST or PUT requests in bytes and returns updated `fetchRequest` object.
  * `WithJsonData(data any)` - sets JSON body data for POST or PUT requests as any object and returns updated `fetchRequest` object. It also sets header `Content-Type` to `application/json`
  * `WithFormData(data object)` - sets Form body data with data in passed object for POST or PUT requests and returns updated `fetchRequest` object. It also sets header `Content-Type` to `application/x-www-form-urlencoded;charset=UTF-8` 
  * `Json()` do JSON API request and return result as object with JSON data or null in case of error.
  * `Raw()` do request and return result as raw data in bytes or null in case of error.
  * `String()` do request and return result as string or empty string in case of error.
  Example:
  ```javascript
    // this function will return IP of your server after 1 second and cache it on subsequent requests.
    function example_function() {
      return cache("test", "1 minute", function () {
        const res = fetch("http://httpbin.org/delay/1").WithMethod("POST").WithJsonData({some_var: "some_value"}).Json()
        if (res) {
          // httpbin returns origin IP address in "origin" field
          return res.origin
        } else {
          console.log("Some error occured fetching from httpbin")
          return "" // some error occured
        }
      })
    }
  ```
  Using `fetch()` function you can easily use other scripts in different languages, like `PHP` to get some other data. Just pass to your other script some data using `POST` or `GET` request and get output data.

## Site javascript build system

In `js` path located javascript build files tree, based on npm/yarn packaging. in the root you can create entries like `main.ts` (in [Typescript](https://www.typescriptlang.org/) language), `video.js`, etc. 
Each entry will become the ready built file with same name and with `.js`extension in `public` folder (or in folder under `public` as configured in [Site Configuration](#site-configuration)). If you imported `css` files from your entries, it also will be in same path with same name and extension `.css`. In entry files you can use any [NPM js](https://www.npmjs.com/) packages. To start working with your `js` build system you need to initialize it first:
1. Download and install [nodejs](https://nodejs.org/en/download/).
2. In command change directory to your `js` path and run:
```shell
npm install
```
Now you can install any new package from [NPM js](https://www.npmjs.com/) with command `npm install <package name>` from your `js` path. And now, if you change any entry file in `js` folder, script automatically rebuilds javascript and copy new result file to `public` folder. If any error occurs, script will output them in standard output in dev mode and to standard logging system in production mode. So, when you start ./totaltube-frontend in dev mode on `windows`, just look in the window you started it to see any errors. In `linux` you can see errors with command `journalctl -u totaltube-frontend -f`. The building is very fast and takes tens of milliseconds. 

## Site css build system

For building css for site, we use [Sass](https://sass-lang.com/documentation/). Sass is a stylesheet language that’s compiled to CSS. It allows you to use variables, nested rules, mixins, functions, and more, all with a fully CSS-compatible syntax. Sass helps keep large stylesheets well-organized and makes it easy to share design within and across projects. 

All sass files are located in `scss` folder. Entry `scss` files are configured in [Site Configuration](#site-configuration). The result built `css` file with same name as entry file will be copied to `public` folder or to the [configured](#site-configuration) destination. Css will be built on each change of any `.scss` files. Errors, like with js building, will be in standard output for dev mode on `windows` and in standard logging system in production mode on `linux`. The building is very fast and takes tens of milliseconds.
