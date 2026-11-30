param(
    [Parameter(Mandatory)][string]$MySQLBin,
    [ValidateSet('All','Live','Upgrade','Team','TeamLive','TeamCapacity','Documents')][string]$Scenario = 'All',
    [string]$PreviousBinary
)

$ErrorActionPreference = 'Stop'
$project = Split-Path $PSScriptRoot -Parent
$mysqlBinPath = (Resolve-Path -LiteralPath $MySQLBin).Path
$mysql = Join-Path $mysqlBinPath 'mysql.exe'
$mysqladmin = Join-Path $mysqlBinPath 'mysqladmin.exe'
$mysqld = Join-Path $mysqlBinPath 'mysqld.exe'
$root = (New-Item -ItemType Directory -Force -Path (Join-Path $project '.local')).FullName
$name = 'mysql-' + [guid]::NewGuid().ToString('N')
$fixture = (New-Item -ItemType Directory -Path (Join-Path $root $name)).FullName
$data = (New-Item -ItemType Directory -Path (Join-Path $fixture 'data')).FullName
$init = Join-Path $fixture 'init.sql'
$password = [guid]::NewGuid().ToString('N')
$rootPassword = [guid]::NewGuid().ToString('N')
$listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
$listener.Start()
try { $port = $listener.LocalEndpoint.Port } finally { $listener.Stop() }
$argsForMySQL = @('--no-defaults', '--mysqlx=OFF', '--innodb-buffer-pool-size=48M', '--max-connections=28',
    ('--basedir="{0}"' -f (Split-Path $mysqlBinPath -Parent)), ('--datadir="{0}"' -f $data),
    ('--log-error="{0}/mysql.log"' -f $fixture))
$client = @('--no-defaults', '--protocol=TCP', '--host=127.0.0.1', "--port=$port")
$variables = @{
    MYSQL_PWD = $password
    MEMORY_TEST_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_test"
    MEMORY_TEST_RESTORE_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_before"
    MEMORY_TEST_EVAL_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_eval"
    MEMORY_TEST_MODEL_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_model"
    MEMORY_TEST_WEB_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_web"
    MEMORY_TEST_TEAM_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_team"
    MEMORY_TEST_TEAM_POLICY_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_team_policy"
    MEMORY_TEST_TEAM_RESTORE_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_team_restore"
    MEMORY_TEST_TEAM_QUALITY_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_team_quality"
    MEMORY_TEST_DOCUMENT_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_documents"
    MEMORY_TEST_DOCUMENT_WEB_DSN = "memory_test:$password@tcp(127.0.0.1:$port)/memory_document_web"
}
$original = @{}
$process = $null
foreach ($item in $variables.Keys) { $original[$item] = [Environment]::GetEnvironmentVariable($item, 'Process') }
try {
    $initial = Start-Process -FilePath $mysqld -ArgumentList ($argsForMySQL + '--initialize-insecure') -PassThru -Wait -WindowStyle Hidden
    if ($initial.ExitCode -ne 0) { throw 'Unable to initialize disposable MySQL' }
    @"
ALTER USER 'root'@'localhost' IDENTIFIED BY '$rootPassword';
CREATE DATABASE memory_test CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
CREATE USER 'memory_test'@'127.0.0.1' IDENTIFIED BY '$password';
GRANT ALL ON memory_test.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_before CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_before.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_eval CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_eval.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_model CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_model.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_web CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_web.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_team CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_team.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_team_policy CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_team_policy.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_team_restore CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_team_restore.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_team_quality CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_team_quality.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_documents CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_documents.* TO 'memory_test'@'127.0.0.1';
CREATE DATABASE memory_document_web CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
GRANT ALL ON memory_document_web.* TO 'memory_test'@'127.0.0.1';
"@ | Set-Content -LiteralPath $init -Encoding ascii
    $process = Start-Process -FilePath $mysqld -ArgumentList ($argsForMySQL + @('--bind-address=127.0.0.1', "--port=$port", ('--init-file="{0}"' -f $init))) -PassThru -WindowStyle Hidden
    foreach ($item in $variables.Keys) { [Environment]::SetEnvironmentVariable($item, $variables[$item], 'Process') }
    $version = $null
    for ($attempt = 0; $attempt -lt 40; $attempt++) {
        if ($process.HasExited) { throw 'Disposable MySQL exited before startup' }
        $version = & $mysql @client --user=memory_test --database=memory_test --batch --skip-column-names '--execute=SELECT VERSION()' 2>$null
        if ($LASTEXITCODE -eq 0 -and $version) { break }
        Start-Sleep -Milliseconds 250
    }
    if ($version -notmatch '^8\.4\.') { throw 'Expected MySQL 8.4' }
    Remove-Item -LiteralPath $init
    Write-Output "Disposable MySQL $version"
    Push-Location -LiteralPath $project
    try {
        switch ($Scenario) {
            'Live' { go test -v -count=1 -run '^TestLiveModel$' ./internal/memory }
            'Team' { go test -v -count=1 -timeout 5m -run '^TestTeam(Lifecycle|MembershipExpiry|QualityQueue)$' ./internal/memory }
            'TeamLive' { go test -v -count=1 -timeout 10m -run '^TestTeamLive$' ./internal/memory }
            'TeamCapacity' { go test -v -count=1 -timeout 8m -run '^TestTeamCapacity$' ./internal/memory }
            'Documents' { go test -v -count=1 -timeout 5m -run '^TestDocuments' ./... }
            'Upgrade' {
                if (!$PreviousBinary) { throw 'Pass the previous release binary with -PreviousBinary.' }
                & "$PSScriptRoot/test-upgrade.ps1" -PreviousBinary $PreviousBinary -MySQLBin $mysqlBinPath -SQLPort $port -Fixture $fixture
            }
            'All' { go test -v -count=1 -timeout 5m ./... }
        }
    } finally {
        Pop-Location
    }
    if ($LASTEXITCODE -ne 0) { throw "Failed $Scenario scenario" }
} finally {
    if (Test-Path -LiteralPath $init) { Remove-Item -LiteralPath $init }
    if ($process -and !$process.HasExited) {
        $env:MYSQL_PWD = $rootPassword
        & $mysqladmin @client --user=root --connect-timeout=2 shutdown 2>$null
        if (!$process.WaitForExit(5000)) { Stop-Process -InputObject $process }
    }
    foreach ($item in $original.Keys) { [Environment]::SetEnvironmentVariable($item, $original[$item], 'Process') }
    if (Test-Path -LiteralPath $fixture) {
        $absolute = (Resolve-Path -LiteralPath $fixture).Path
        if ((Split-Path -Parent $absolute) -ne $root -or (Split-Path -Leaf $absolute) -ne $name) {
            throw 'Disposable MySQL cleanup refused the resolved path'
        }
        Remove-Item -LiteralPath $absolute -Force -Recurse
    }
}
