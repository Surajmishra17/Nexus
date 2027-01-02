param(
    [ValidatePattern('^http://(127\.0\.0\.1|localhost|\[::1\]):[0-9]{1,5}/?$')]
    [string]$GatewayUrl = 'http://127.0.0.1:8080',
    [ValidateRange(1, 30)][int]$Requests = 16
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Net.Http
$base = [Uri]$GatewayUrl
if (-not $base.IsLoopback -or $base.Port -lt 1) { throw 'Use a local HTTP gateway with an explicit port.' }
$key = $env:NEXUS_FREE_KEY
if (-not $key) {
    $secret = Read-Host 'Local free plan API key' -AsSecureString
    $key = [Net.NetworkCredential]::new('', $secret).Password
}
if ($key -cnotmatch '^nx_[a-f0-9]{64}$') { throw 'Expected a Nexus demo key.' }
$handler = [System.Net.Http.HttpClientHandler]::new()
$handler.AllowAutoRedirect = $false
$handler.UseProxy = $false
$client = [System.Net.Http.HttpClient]::new($handler)
$client.Timeout = [TimeSpan]::FromSeconds(10)
function Invoke-NexusDemoRequest([string]$Path, [string]$Credential) {
    $request = [System.Net.Http.HttpRequestMessage]::new([System.Net.Http.HttpMethod]::Get, [Uri]::new($base, $Path))
    try {
        $request.Headers.Add('X-API-Key', $Credential)
        $response = $client.SendAsync($request).GetAwaiter().GetResult()
        try { [int]$response.StatusCode } finally { $response.Dispose() }
    } finally { $request.Dispose() }
}
try {
    $codes = @(
        Invoke-NexusDemoRequest '/api/users/42' 'invalid-demo'
        Invoke-NexusDemoRequest '/api/orders/42' $key
        for ($i = 0; $i -lt $Requests; $i++) {
            Invoke-NexusDemoRequest '/api/users/42' $key
        }
    )
    $codes | Group-Object | Select-Object @{Name='HTTP';Expression={$_.Name}}, Count
    Write-Host 'Open http://127.0.0.1:3001/d/nexus-overview and inspect Traffic, Backend health and Authentication. A fast free-plan burst can trigger 429.'
} finally {
    $client.Dispose()
    $key = $null
}
