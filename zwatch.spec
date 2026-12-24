%global debug_package %{nil}

Name:           zwatch
Version:        0.1.7
Release:        1%{?dist}
Summary:        给没上 systemd 的脚本程序用的看门狗

License:        Apache-2.0
URL:            https://gitee.com/zwatch/zwatch
Source0:        %{name}-%{version}.tar.gz

BuildArch:      x86_64

%description
zwatch 是给没有用 systemd 管理的脚本程序用的看门狗：
按 pid 文件 / 命令行关键字 / TCP 端口判断目标是否存活，
挂了自动执行启动脚本拉起，支持重启上限防风暴、状态查看与手动启停。
单文件静态二进制，无需 systemd，全中文交互。

%prep
%setup -q

%build
# 二进制已预先交叉编译好，无需构建

%install
install -Dm0755 %{name} %{buildroot}%{_bindir}/%{name}
install -Dm0644 README.md %{buildroot}%{_docdir}/%{name}/README.md
install -Dm0644 LICENSE %{buildroot}%{_docdir}/%{name}/LICENSE
install -Dm0644 config.example.yaml %{buildroot}%{_docdir}/%{name}/config.example.yaml

%files
%{_bindir}/%{name}
%{_docdir}/%{name}/README.md
%{_docdir}/%{name}/LICENSE
%{_docdir}/%{name}/config.example.yaml

%changelog
* Thu Dec 24 2026 zwatch <zwatch@localhost> - 0.1.7-1
- 非 root 用户执行 zwatch 时明确提示权限不足，不再误报「看门狗没有在运行」

* Thu Dec 24 2026 zwatch <zwatch@localhost> - 0.1.6-1
- user：start/stop 改用 su - <用户> 以该用户登录环境执行，自动加载 profile 环境变量
- 修复 zwatch run -c 相对路径配合 -d 后台启动时找不到配置的问题

* Thu Dec 24 2026 zwatch <zwatch@localhost> - 0.1.5-1
- 新增 target 级 user 字段：start/stop 命令以指定用户身份执行（避免 root 拉起的进程属主变成 root）
- 目标详情新增显示「执行用户」

* Tue Dec 23 2025 zwatch <zwatch@localhost> - 0.1.4-1
- 新增 zwatch history [名称]：查看所有目标的历史宕机/重启/手动启停记录
- 历史记录加入手动操作：手动停止、手动启动、手动重启

* Tue Dec 23 2025 zwatch <zwatch@localhost> - 0.1.3-1
- 界面调整：zwatch status 精简为「运行行 + 表格」
- 直接执行 zwatch（无参数）显示 配置/日志/操作 提示 + 每个目标详情
- zwatch status <名称> 新增「历史宕机/重启」记录

* Tue Dec 23 2025 zwatch <zwatch@localhost> - 0.1.2-1
- 只写 port 也能反查到监听该端口的进程 PID（不必再写 pattern）

* Tue Dec 23 2025 zwatch <zwatch@localhost> - 0.1.1-1
- pattern 匹配支持带空格的多参数片段（如 "java -jar myapp.jar" 这种 ps 里看到的整段命令）
- 修正重启计数：守护启动时已在运行的目标，首次自动拉起也计入「重启」次数

* Tue Dec 23 2025 zwatch <zwatch@localhost> - 0.1.0-1
- 首个版本：pid_file / pattern / port 存活判断；挂了执行 start 拉起；
  重启上限与统计窗口；status / start / stop / restart / reload / shutdown / check / init
