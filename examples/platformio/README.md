# 合成 PlatformIO 接入示例

本目录用于演示固件项目如何在构建前调用 yofut 宿主机静态检查：

- `platformio.ini` 使用 `extra_scripts` 挂载 `pre:tools/yofut_prelint.py`；
- 脚本只执行 `yofut check --ci --frozen`，不会递归调用 `pio run`；
- 不烧录设备、不连接生产服务。

真实固件项目的 A/B 构建、Xtensa 工具链、`.su` 栈用量与实板验收由业务仓库提供；
缺少 PlatformIO/Xtensa 环境时，本仓库只能提供宿主机回归证据，不能宣称 A16 已通过。