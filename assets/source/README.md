# agent-hud 桌面控制台

横幅和社交分享图使用同一台控制台。紫色按键、橙色旋钮和终端提示符组成标记，图形与接入的助手数量无关。宿主列表保留省略号，架构图保留扩展入口。

## 编辑入口

| 需要修改的内容 | 源文件 |
| --- | --- |
| 横幅和分享图里的控制台 | [浅色场景](console-light.blend) · [深色场景](console-dark.blend) |
| 三行预设的立体插图 | [浅色场景](stack-light.blend) · [深色场景](stack-dark.blend) |
| 五种语言的文案 | [labels.json](labels.json) |
| 标志、字标、横幅、宿主列表和分享图 | [brand.py](brand.py) |
| 模块图标与图标总览 | [modules.py](modules.py) |
| 章节标题、架构图和预设图 | [diagrams.py](diagrams.py) |
| 配色、字形路径与渲染图合成 | [graphics.py](graphics.py) |

输出 SVG 的文字已转为路径，三维图像内嵌在 SVG 内。查看成品无需本机字体、Blender 或网络。README 配图和模块图标使用 `prefers-color-scheme` 切换明暗，默认浅色。

## 重新导出

从这个目录运行下列命令。未指定 `--output` 时会重新生成上一级 `brand/` 与 `readme/` 中的 86 份设计文件，保留 `readme/screenshots/` 中的实机截图。先用独立输出目录检查效果。

```sh
uv run --python 3.13 --with-requirements requirements.txt python -B build.py --output /tmp/agent-hud-artwork
```

正式更新时使用以下命令。

```sh
uv run --python 3.13 --with-requirements requirements.txt python -B build.py
```

排版使用 macOS 字体 Arial Rounded MT Bold、Avenir Next、Hiragino Sans GB、Heiti TC、Hiragino Sans 和 Apple SD Gothic Neo，以及 `~/Library/Fonts/SourceCodePro-Semibold.ttf`。其他系统可在 `graphics.py` 的 `FONTS` 中修改路径与字库索引。场景中已打包的 Source Code Pro Bold 附有 [字体许可](SourceCodePro-OFL.txt)。

## 更新三维画面

工程使用 Blender 5.3 和 Cycles，内含相机、光源和材质。默认合成使用 `renders/` 的 JPEG 底图。修改场景后可用下列命令渲染，生成的同名 PNG 会优先于 JPEG 参与合成。只改文案或图标时可以跳过渲染。

```sh
for scene in console-light console-dark stack-light stack-dark
do
  /Applications/Blender.app/Contents/MacOS/Blender --background "$scene.blend" --python-expr 'import bpy; bpy.ops.render.render(write_still=True)'
done
```

## 扩展宿主

在 `brand.py` 的 `HOSTS` 中新增名称和传输方式。横幅按可用宽度显示示例，架构图从同一份列表绘制。添加宿主后检查五种语言的排版。预设图中的左右栏和窄屏隐藏规则对应仓库的 `internal/domain/config/presets.go`。

