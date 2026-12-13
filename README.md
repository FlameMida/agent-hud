# agent-hud · Desk Console

This branch serves the [project website](https://flamemida.github.io/agent-hud/) on GitHub Pages. The [CLI and documentation](https://github.com/FlameMida/agent-hud/tree/main) live on main.

Open a static server in this directory to preview the site. No bundler is needed.

```sh
python3 -m http.server 8080 --bind 127.0.0.1
```

The locale picker accepts en, zh-CN, zh-TW, ja and ko. Add `?lang=zh-CN` to the URL to select Simplified Chinese. Each localized film uses the same 30-second original score. Caption tracks are in `media/*.vtt`.

The visual assets use the Desk Console artwork. Plus Jakarta Sans is distributed under the SIL Open Font License included in `media/Jakarta-OFL.txt`.
