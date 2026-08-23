---
name: totaltube-frontend
description: Use when helping configure Totaltube Frontend sites, write templates, build custom JavaScript functions/routes, tune site config, routing, multilingual setup, SEO tags, comments, DMCA, and site assets. This skill is for site operators and template authors.
---

# Totaltube Frontend

Use this skill when user asks to configure a Totaltube Frontend site, edit `config.toml` or `config-translations.toml`, create or fix `.twig` templates, write `extensions/function-*.js`, create custom `extensions/route-*.js`, tune routes, set up multilingual domains, or explain available template helpers.

Full reference: [LLMS.txt](LLMS.txt)

## Scope

Work with site-level files only:

- `config.toml`
- `config-translations.toml`
- `templates/*.twig`
- `extensions/function-*.js`
- `extensions/route-*.js`
- `scss/*`
- `js/*`
- `public/*` assets when needed

Do not guide users to change the frontend server engine for normal customization.

## Fast workflow

1. Identify site folder and exact target: route config, template, custom function, custom route, SCSS/JS, or SEO/comment/DMCA setup.
2. Prefer built-in route helpers, template tags and helper functions before adding custom code.
3. Use `{% link %}` or `link()` for URLs, not hardcoded paths.
4. Use `{% fetch %}` or `get_*` helpers for content/categories/models/channels/static pages/searches.
5. Use `{% dynamic %}` for request-specific values: cookies, headers, IP, country, user agent, response cookies/redirects.
6. Keep UI/template translations in `config-translations.toml` and call `translate*` helpers from templates/extensions.
7. Do not manually compile SCSS or TypeScript; running server handles configured entries.
8. Keep docs and answers user-facing: behavior, config, templates, extensions. No engine-file references.

## Key template tools

Tags:

- `{% fetch %}...{% endfetch %}`
- `{% link %}`
- `{% canonical %}`
- `{% alternate "lang" %}`
- `{% alternates %}`
- `{% sitemap_alternates %}`
- `{% page_link 2 %}`
- `{% prevnext %}`
- `{% dynamic include "file.twig" %}`
- `{% sort items type="title" %}`
- `{% cdata %}...{% endcdata %}`

Important helpers:

- `link(route, key, value, ...)`
- `alternate_url(lang)`
- `static(path)`
- `pagination()`
- `translate(text)`, `translate_title(item)`, `translate_description(item)`, `translate_query(query)`
- `get_content(...)`, `get_content_item(...)`, `get_static_page(...)`, `get_static_pages(...)`
- `get_categories_list(...)`, `get_models_list(...)`, `get_channels_list(...)`
- `get_top_content(...)`, `get_top_categories(...)`, `get_top_searches(...)`, `get_random_searches(...)`
- `get_category(...)`, `get_model(...)`, `get_category_top(...)`
- `set_cookie(...)`, `redirect_to(...)`, `custom_send(...)`, `parse_ua(...)`, `log(...)`

## Custom route skeleton

```javascript
function cacheKey() {
  return "route-name:" + params.slug
}

function cacheTtl() {
  return 3600
}

function prepare() {
  return {
    title: "Page title",
  }
}

function render() {
  // Return nothing to render templates/custom-route-name.twig.
  // Return string for raw response.
  // Return object for JSON response.
}
```

## Common gotchas

- Custom route `cacheKey()` must include route/query params that change output.
- Returning object from `render()` sends JSON; omit return to render template.
- `cookies`, `headers`, `ip`, `country_group_id`, `set_cookie()` and redirects should not be used in cached HTML without `{% dynamic %}` or disabled cache.
- Use `language_domains`, `{% alternates %}`, `{% canonical %}` and `alternate_url(lang)` for multilingual SEO.
- Use `translate()`/`translate_title()`/`translate_description()`/`translate_query()` plus `config-translations.toml`; do not hardcode translated UI strings into shared templates.
- Do not hardcode language prefixes or content URLs when route helpers can build them.
- `backup` command is reserved; do not describe it as a working backup solution.
