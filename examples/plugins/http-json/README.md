# HTTP / JSON

A plugin of The Ark that reads values out of the JSON that an HTTP address answers with, and an example of how to write one with [`pkg/pluginsdk`](../../../pkg/pluginsdk/plugin.go).

Numbers are kept over time, and every number and every true or false can be used in an alert rule. The values are shown on a page, in a widget, in an embed and on a badge. Embeds and badges never have texts, the address or the headers in them.

## Install

```sh
examples/plugins/http-json/build.sh   # or GOARCH=arm64 examples/plugins/http-json/build.sh
```

This writes `dist/http-json_linux_<arch>.tar.gz`. Upload it under Settings -> Plugins, review its permissions, and enable it.

## Configure

| Field                | What it is                                                              |
| -------------------- | ----------------------------------------------------------------------- |
| `url`                | The address, `http://` or `https://`                                    |
| `method`             | `GET` (default) or `POST`                                               |
| `headers`            | An object with headers that are no secret                               |
| `timeout_sec`        | 1 to 15, 10 by default                                                  |
| `allow_insecure_tls` | Accept any certificate                                                  |
| `fields`             | A list of values: `key`, `json_path`, and optionally `label` and `unit` |

```json
[
  { "key": "load", "label": "Load", "json_path": "system.load[0]", "unit": "%" },
  { "key": "healthy", "label": "Healthy", "json_path": "system.healthy" }
]
```

The secret has a `bearer_token`, or a `header_name` and a `header_value`, or nothing.

In an alert rule, the signal of a value is `value.<key>`.

## Files

- `ark-plugin.json`: what the plugin is and asks for. The build fills in the SHA-256.
- `main.go`: hands the plugin to `pluginsdk.Serve`.
- `plugin.go`: the manifest, and what is made of the values.
- `config.go`, `read.go`: the config, the secret and the request.
