@echo off
rem Opens the web interface. Before setup it also shows the code that unlocks the page.
net session >nul 2>&1 || (powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs" & exit /b)
start "" https://localhost:8443
"%~dp0adguard-cluster-manager.exe" setup-code 2>nul && (
  echo.
  echo Enter this code on the page that has just opened. Your browser warns about the certificate,
  echo because it was created on this computer. That is expected.
  echo.
  pause
)
