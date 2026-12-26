"""轻量文本翻译工具包。

纯标准库实现，零第三方依赖，可直接落在一台只装 python3 的机器上跑。

最快入口（不起服务、不写状态）：

    from translator import translate
    print(translate("Hello, world.", to="zh"))

属性全部惰性加载，import 本包不会拉起网络栈。
"""

__version__ = "0.4.0"

__all__ = [
    "translate",
    "translate_file",
    "make_translator",
    "client_for",
    "reset",
    "MissingApiKey",
    "Config",
    "Tier",
    "register_tier",
    "unregister_tier",
    "add_directive",
    "register_transform",
    "apply_transforms",
    "load_profile",
    "list_tiers",
]

_LAZY = {
    "translate": ("api", "translate"),
    "translate_file": ("api", "translate_file"),
    "make_translator": ("api", "make_translator"),
    "client_for": ("api", "client_for"),
    "reset": ("api", "reset"),
    "MissingApiKey": ("api", "MissingApiKey"),
    "Config": ("config", "Config"),
    # 扩展点，包里直接可达：from translator import register_tier
    "Tier": ("armor", "Tier"),
    "register_tier": ("prompts", "register_tier"),
    "unregister_tier": ("prompts", "unregister_tier"),
    "add_directive": ("prompts", "add_directive"),
    "register_transform": ("prompts", "register_transform"),
    "apply_transforms": ("prompts", "apply_transforms"),
    "load_profile": ("prompts", "load_profile"),
    "list_tiers": ("prompts", "list_tiers"),
}


def __getattr__(name):
    hit = _LAZY.get(name)
    if hit is None:
        raise AttributeError(f"module {__name__!r} has no attribute {name!r}")
    mod, attr = hit
    from importlib import import_module
    return getattr(import_module(f".{mod}", __name__), attr)


def __dir__():
    return sorted(list(globals()) + list(_LAZY))
