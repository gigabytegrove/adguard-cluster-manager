$ErrorActionPreference = 'Stop'

$signature = '(?i)(^|[^a-z0-9])(adguardhome[-_]?sync|adguard[-_]?sync|adguard[-_]?home[-_]?sync|sync[-_]?adguardhome|sync[-_]?adguard)([^a-z0-9]|$)'
$conflicts = New-Object 'System.Collections.Generic.List[string]'

try {
    foreach ($service in Get-CimInstance Win32_Service) {
        $identity = "$($service.Name) $($service.DisplayName) $($service.PathName)"

        if ($identity -match $signature) {
            $conflicts.Add(
                "Conflicting Windows service: $($service.Name) [$($service.State)]. Disable and remove its deployment."
            )
        }
    }

    foreach ($process in Get-CimInstance Win32_Process) {
        if ("$($process.Name) $($process.ExecutablePath)" -match $signature) {
            $conflicts.Add(
                "Conflicting synchronization process: PID $($process.ProcessId). Stop and remove its deployment."
            )
        }
    }

    foreach ($task in Get-ScheduledTask) {
        $identity = "$($task.TaskName) $($task.TaskPath)"

        foreach ($action in $task.Actions) {
            $identity += " $($action.Execute) $($action.Arguments)"
        }

        if ($identity -match $signature) {
            $conflicts.Add(
                "Conflicting scheduled task: $($task.TaskPath)$($task.TaskName). Disable and remove its deployment."
            )
        }
    }

    foreach ($runtime in @('docker', 'podman')) {
        $command = Get-Command $runtime -CommandType Application -ErrorAction SilentlyContinue

        if (-not $command) {
            continue
        }

        $containers = @(
            & $command.Source ps -a --format '{{.ID}} {{.Names}} {{.Image}}' 2>$null
        )

        if ($LASTEXITCODE -ne 0) {
            throw "Unable to inspect $runtime containers."
        }

        foreach ($entry in $containers) {
            if ([string]::IsNullOrWhiteSpace($entry)) {
                continue
            }

            $id = ($entry -split '\s+')[0]

            if ($entry -match $signature) {
                $conflicts.Add(
                    "Conflicting $runtime container: $id. Disable its deployment and remove the container."
                )
                continue
            }

            $metadata = & $command.Source inspect --format '{{json .Config.Entrypoint}} {{json .Config.Cmd}} {{json .Config.Labels}}' $id 2>$null

            if ($LASTEXITCODE -ne 0) {
                throw "Unable to inspect $runtime container $id."
            }

            if (($metadata -join ' ') -match $signature) {
                $conflicts.Add(
                    "Conflicting $runtime container: $id. Disable its deployment and remove the container."
                )
            }
        }
    }
}
catch {
    [Console]::Error.WriteLine(
        "Synchronization preflight could not complete: $($_.Exception.Message)"
    )
    exit 1
}

if ($conflicts.Count -gt 0) {
    foreach ($conflict in $conflicts) {
        [Console]::Error.WriteLine($conflict)
    }

    [Console]::Error.WriteLine(
        'AGCM setup blocked. Disable and remove conflicting AdGuard synchronization software, then retry.'
    )

    exit 1
}

exit 0
