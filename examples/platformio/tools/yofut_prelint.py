# 合成 PlatformIO 前置检查脚本。
# 仅调用宿主机的 yofut，不访问设备、不启动完整构建，也不修改业务源码。

import os

Import("env")  # noqa: F821 - PlatformIO SCons 注入


def run_host_lint(source, target, env):  # noqa: ARG001
    yofut = os.environ.get("YOFUT_BIN", "yofut")
    # 只执行宿主机静态检查；禁止在钩子中递归启动完整构建。
    result = env.Execute('"%s" check --ci --frozen --format json --root .' % yofut)
    if result:
        raise RuntimeError("yofut 宿主机检查失败，拒绝继续构建")


env.AddPreAction("buildprog", run_host_lint)