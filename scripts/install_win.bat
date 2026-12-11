@echo off
chcp 65001 >nul
setlocal

echo =======================================================
echo   MiniKVM Windows 11 一键安装与启动脚本
echo =======================================================

set "INSTALL_DIR=%LOCALAPPDATA%\MiniKVM"
set "SRC_EXE=%~dp0MiniKVM.exe"
if not exist "%SRC_EXE%" set "SRC_EXE=%~dp0..\bin\MiniKVM.exe"

if not exist "%SRC_EXE%" (
    echo [错误] 未找到 MiniKVM.exe，请将本脚本与 MiniKVM.exe 放在同一目录！
    pause
    exit /b 1
)

taskkill /F /IM minikvm-master.exe >nul 2>&1
taskkill /F /IM MiniKVM.exe >nul 2>&1
if not exist "%INSTALL_DIR%" mkdir "%INSTALL_DIR%"
copy /Y "%SRC_EXE%" "%INSTALL_DIR%\MiniKVM.exe" >nul

echo [1/3] 正在配置 Windows 防火墙规则...
netsh advfirewall firewall delete rule name="MiniKVM App" >nul 2>&1
netsh advfirewall firewall delete rule name="MiniKVM Master App" >nul 2>&1
netsh advfirewall firewall delete rule name="MiniKVM Master TCP" >nul 2>&1
netsh advfirewall firewall delete rule name="MiniKVM Master UDP" >nul 2>&1
netsh advfirewall firewall delete rule name="MiniKVM Master HTTP" >nul 2>&1
netsh advfirewall firewall add rule name="MiniKVM App" dir=in action=allow program="%INSTALL_DIR%\MiniKVM.exe" profile=any enable=yes >nul 2>&1
netsh advfirewall firewall add rule name="MiniKVM Master TCP" dir=in action=allow protocol=TCP localport=24800 profile=any enable=yes >nul 2>&1
netsh advfirewall firewall add rule name="MiniKVM Master UDP" dir=in action=allow protocol=UDP localport=24801 profile=any enable=yes >nul 2>&1
netsh advfirewall firewall add rule name="MiniKVM Master HTTP" dir=in action=allow protocol=TCP localport=24802 profile=any enable=yes >nul 2>&1

echo [2/3] 正在创建桌面快捷方式...
powershell -NoProfile -Command "$ws = New-Object -ComObject WScript.Shell; $s = $ws.CreateShortcut([Environment]::GetFolderPath('Desktop') + '\MiniKVM.lnk'); $s.TargetPath = '%INSTALL_DIR%\MiniKVM.exe'; $s.WorkingDirectory = '%INSTALL_DIR%'; $s.Save()" >nul 2>&1

echo [3/3] 安装完成！正在后台静默启动 MiniKVM 桌面窗口...
start "" "%INSTALL_DIR%\MiniKVM.exe"
