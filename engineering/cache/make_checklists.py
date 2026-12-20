"""Build blank review sheets from the 2026-12-19 audit, without modifying results."""
import csv
from collections import Counter, defaultdict
from pathlib import Path
from sys import argv

SOURCE = Path(__file__).resolve().parents[1] / "page-speed-2026-12-19"
SCENES = "首次联网 再次打开 返回 跨平台切换 重启 过期更新 连续翻页 断网 弱网 账号切换 满载 升级".split()
SYSTEM = {
    "三端": {
        "导航": "本地首页 继续观看 历史 收藏 全局搜索 搜索建议 搜索历史 搜索分区 详情返回",
        "媒体": "缩略图 头像 大图 详情 相关作品 选集 选季 播放器 倍速 清晰度 音轨 字幕 弹幕 进度预览 拖动回读 自动下一集 直播",
        "账户及设置": "账户详情 登录 退出 切换账号 代理 WebDAV 诊断",
        "规划功能": "存储与缓存 容量配置 分类清理 低存储保护 预加载设置 性能统计 重置学习 删除账号本地数据",
    },
    "苹果": {
        "阅读与听书": "书城 书架 历史 目录 目录搜索 书签 章评 段评 正文 翻页 滚动 排版 自动阅读 音色 播放进度 离线章节 批量下载 迷你播放器",
        "其他入口": "下载管理 二维码登录 短信登录 Cookie导入 播放偏好 字幕与弹幕设置",
    },
    "iOS": {"原生界面": "底部标签 影视平台切换 iPad侧栏 画中画 实时活动 锁屏控制"},
    "Mac": {"原生界面": "侧栏 菜单栏 快捷键 独立播放窗口 红果分屏 悬浮播放"},
    "Android TV": {"电视入口": "遥控焦点 触控搜索 T9键盘 字母键盘 长按菜单 伴侣配对 手机遥控 平台显隐 片源管理 网盘目录 直播分组 播放线路 诊断弹窗"},
}


def rows(name):
    with (SOURCE / name).open(encoding="utf-8-sig", newline="") as f:
        reader = csv.reader(f)
        next(reader)
        for line in reader:
            yield f"{name}#{reader.line_num}", line


def build():
    pages, findings = [], []
    devices = defaultdict(set)
    clients = list(rows("clients.csv"))
    core = [(ref, r) for ref, r in rows("core.csv") if r[0] == "扩展复测"]
    labels = {(r[2], r[3].split(" ", 1)[0]): r[3] for _, r in core
              if " " in r[3] and "/" not in r[3]}
    seen = set()

    def add(device, site, kind, name, ref):
        key = (device, site, kind, name)
        if key not in seen:
            seen.add(key)
            pages.append([*key, ref, *["待核"] * len(SCENES), ""])

    def flag(scope, site, name, action, ms, status, ref):
        findings.append([scope, site, name, action, ms, status, ref, "待复核", ""])

    for ref, (env, _, site, channel, action, ms, count, status) in clients:
        device = {"iPhone": "iOS", "Android": "Android TV", "Mac": "Mac"}[env.split()[0]]
        devices[site].add(device)
        name = labels.get((site, channel), channel)
        if action == "首屏请求":
            add(device, site, "客户端频道", name, ref)
        if status not in ("成功", "命中") or (action == "读取预览" and float(ms) > 50):
            reason = "预览链路超过50毫秒" if status == "命中" else status
            flag(env, site, name, action, ms, reason, ref)

    for ref, (_, _, site, path, ms, code, count, status, _) in core:
        if status not in ("成功", "命中", "无预览", "空列表或仅返回选项") or float(ms) > 1000:
            flag("共享内核", site, path, "扩展复测", ms, status + " HTTP/探测码 " + code, ref)
        if path.startswith("preview/") or (site, path.split(" ", 1)[0]) in labels:
            continue
        targets = ("iOS", "Mac", "Android TV") if site == "core" else sorted(devices[site])
        if not targets:
            raise ValueError(f"未归属平台 {site}")
        for device in targets:
            add(device, site, "接口候选，核对可达性", path, ref)

    for ref, (kind, gender, name, action, ms, code, count) in rows("categories.csv"):
        if code != "200" or float(ms) > (50 if kind == "本地预览" else 1000):
            flag("分类专项", "fanqie", gender + "/" + name, kind + "/" + action, ms,
                 "复测超过时长参考线" if code == "200" else code, ref)
    first = set()
    for ref, (run, name, stage, ms, batch, count) in rows("first-results.csv"):
        if stage == "站点返回" and run in first:
            continue
        if stage == "站点返回":
            first.add(run)
        if float(ms) > 1000:
            note = "首批超过1秒" if stage in ("频道首批", "公开推荐", "站点返回") else "全量耗时跟踪"
            flag("首批专项第" + run + "轮", name, stage, "分批返回", ms, note, ref)

    for device in ("iOS", "Mac", "Android TV"):
        groups = ["三端", device] if device == "Android TV" else ["三端", "苹果", device]
        for group in groups:
            for kind, names in SYSTEM[group].items():
                for name in names.split():
                    add(device, "应用", kind, name, "人工补充，待核对构建")
    return sorted(pages), findings


def main():
    if len(argv) != 2:
        raise SystemExit("请指定新输出目录，避免覆盖人工验收记录")
    out = Path(argv[1])
    pages, findings = build()
    out.mkdir(parents=True, exist_ok=True)
    tables = [
        ("pages.csv", ["端", "平台", "来源", "入口或操作", "来源定位", *SCENES, "证据或不适用原因"], pages),
        ("findings.csv", ["环境", "平台", "入口", "阶段", "毫秒", "复核原因", "来源定位", "状态", "复测证据"], findings),
    ]
    if any((out / name).exists() for name, _, _ in tables):
        raise SystemExit("输出文件已存在，请指定新目录")
    for name, columns, data in tables:
        with (out / name).open("x", encoding="utf-8-sig", newline="") as f:
            writer = csv.writer(f, lineterminator="\n")
            writer.writerow(columns)
            for row in data:
                if len(row) != len(columns):
                    raise ValueError(row)
                writer.writerow(["'" + v if v.startswith(("=", "@", "+", "-")) else v for v in row])
        print(name, len(data), Counter(row[0] for row in data))


if __name__ == "__main__":
    main()
