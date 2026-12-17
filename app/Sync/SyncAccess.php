<?php

namespace App\Sync;

use App\Models\Client;
use App\Models\SyncAgent;
use App\Models\SyncToken;
use App\Support\Activity\ActivityLog;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Carbon;
use RuntimeException;

/**
 * A client's access for its shop's sync agent: the setup code that installs it, and revoking it.
 * Used by the client page in the admin panel and by the sync:agent / sync:token commands, and
 * logged when a signed-in panel account does it.
 */
class SyncAccess
{
    /** Where the shop software calls the agent: the same on every shop PC (agent/localserver.go). */
    public const AGENT_URL = 'http://127.83.66.1:8766/ecom/v1';

    public function __construct(private readonly AgentPackage $package) {}

    /** Why no setup code can be made right now, or null when one can. */
    public function setupCodeProblem(?string $baseUrl = null): ?string
    {
        if (! str_starts_with($this->baseUrl($baseUrl), 'https://')) {
            return 'The agent sends its token to this server, so the site address (APP_URL) must start with https://.';
        }
        if (! $this->package->isSigned('amd64') || ! $this->package->isSigned('386')) {
            return 'The agent is not built and signed yet. See docs/SYNC.md.';
        }

        return null;
    }

    /**
     * A new setup code for the client's agent: the server address and a new token. Shown once:
     * only the token's hash is kept.
     *
     * @throws RuntimeException when setupCodeProblem() names a reason
     */
    public function issueSetupCode(Client $client, ?string $baseUrl = null): string
    {
        if ($problem = $this->setupCodeProblem($baseUrl)) {
            throw new RuntimeException($problem);
        }

        [, $token] = SyncToken::issue($client, 'agent');

        $log = app(ActivityLog::class);
        $log->record('created', 'created a shop software setup code for '.$log->describer()->reference($client), $client);

        return AgentPackage::setupCode($this->baseUrl($baseUrl).'/api/sync/v1', $token);
    }

    /**
     * Once an agent installed with a setup code has synced, the client's older setup codes are
     * retired, so only the agent in use can reach the store: an old PC, or a code shared earlier,
     * stops working without anyone having to revoke it. Codes made later (not installed yet) and
     * tokens from `sync:token` are kept. Done by the agent, not a panel account, so not logged.
     */
    public function retireOlderSetupCodes(SyncToken $current): int
    {
        if ($current->name !== 'agent') {
            return 0;
        }

        return SyncToken::active()
            ->where('client_id', $current->client_id)
            ->where('name', 'agent')
            ->where('id', '<', $current->id)
            ->update(['revoked_at' => now()]);
    }

    /** A program name the agent can match: the .exe file name, as Windows shows it. */
    public const PROGRAM_PATTERN = '/^[A-Za-z0-9][A-Za-z0-9 ._()+\-]{0,95}\.exe$/i';

    /**
     * The programs on the shop PC that may call the agent: the billing software's .exe, e.g.
     * MSACCESS.EXE. The agent gets the list with the answer to its next report and refuses any
     * other program. Empty lets any program on that PC call. Logged, as staff change it.
     *
     * @param  list<string>  $programs
     */
    public function setAllowedPrograms(Client $client, array $programs): void
    {
        $programs = collect($programs)->map(fn ($p) => trim((string) $p))->filter()->unique(fn ($p) => strtolower($p))->values()->all();
        foreach ($programs as $program) {
            if (! preg_match(self::PROGRAM_PATTERN, $program)) {
                throw new RuntimeException("\"{$program}\" is not a program name: give the .exe file, e.g. MSACCESS.EXE.");
            }
        }

        $agent = SyncAgent::forClient($client);
        $before = array_values($agent->allowed_programs ?? []);
        if (array_map('strtolower', $before) === array_map('strtolower', $programs)) {
            return;
        }
        $agent->forceFill(['allowed_programs' => $programs ?: null])->save();

        $log = app(ActivityLog::class);
        $log->record('updated', $programs
            ? 'allowed only '.implode(', ', $programs).' to call the shop PC\'s agent of '.$log->describer()->reference($client)
            : 'allowed any program to call the shop PC\'s agent of '.$log->describer()->reference($client), $client,
            changes: [['field' => 'allowed_programs', 'label' => 'allowed programs',
                'old' => $before ? implode(', ', $before) : 'any program', 'new' => $programs ? implode(', ', $programs) : 'any program']]);
    }

    /** Revokes every token the client's agents use; returns how many. */
    public function revoke(Client $client): int
    {
        $count = SyncToken::active()->where('client_id', $client->id)->update(['revoked_at' => now()]);

        if ($count > 0) {
            $log = app(ActivityLog::class);
            $log->record('revoked', 'disconnected the shop PC of '.$log->describer()->reference($client), $client);
        }

        return $count;
    }

    /** Uses the count a list loaded as active_sync_tokens (SyncAccess::withStatus()) when there is one. */
    public function activeTokens(Client $client): int
    {
        return isset($client->active_sync_tokens)
            ? (int) $client->active_sync_tokens
            : SyncToken::active()->where('client_id', $client->id)->count();
    }

    /**
     * Loads what status() reads for a whole list of clients at once, so a long list does not
     * ask the database twice for every row.
     */
    public static function withStatus(Builder $clients): Builder
    {
        return $clients->with('syncAgent')
            ->withCount(['syncTokens as active_sync_tokens' => fn (Builder $tokens) => $tokens->whereNull('revoked_at')]);
    }

    /**
     * The setup .exe for the shop PC's Windows ($arch: amd64 or 386), logged as downloaded for
     * the client it is meant for. Only with its build signed: the installer is built after signing.
     */
    public function agentDownload(Client $client, string $arch): string
    {
        if (! in_array($arch, AgentPackage::ARCHITECTURES, true) || ! $this->package->isSigned($arch)) {
            throw new RuntimeException('The agent is not built and signed yet. See docs/SYNC.md.');
        }
        if (! $this->package->hasInstaller($arch)) {
            throw new RuntimeException('The installer is not built yet. See docs/SYNC.md.');
        }

        $log = app(ActivityLog::class);
        $log->record('downloaded', 'downloaded the sync agent installer for '.self::windows($arch).' for '.$log->describer()->reference($client), $client);

        return $this->package->installerPath($arch);
    }

    /**
     * The agent's version as a person reads it: "1.4.4 · 64-bit Windows 10 / 11". Agents from
     * before 1.4.5 report only their build fingerprint, shown short.
     */
    public static function agentVersion(?SyncAgent $agent): ?string
    {
        $report = $agent?->last_report ?? [];
        if ($release = $report['agent_release'] ?? null) {
            $build = $report['agent_build'] ?? null;

            return $release.($build && in_array($build, AgentPackage::ARCHITECTURES, true) ? ' · '.self::windows($build) : '');
        }

        return $agent?->agent_version ? 'Older build ('.substr($agent->agent_version, 0, 12).')' : null;
    }

    /**
     * When the shop's billing software last called the agent, as the panel shows it: whether its
     * integration really reaches the agent on that PC. Null until the agent has synced.
     *
     * @return array{text: string, color: string, help: ?string}|null
     */
    public static function shopSoftwareCall(?SyncAgent $agent): ?array
    {
        if (! $agent?->last_seen_at) {
            return null;
        }
        $report = $agent->last_report ?? [];
        $release = $report['agent_release'] ?? null;
        if (! $release || version_compare($release, '1.4.7', '<')) {
            return ['text' => 'Not reported', 'color' => 'gray', 'help' => 'Shown by agent 1.4.7 or later. Install the latest one on the shop PC.'];
        }
        if (! ($at = $report['shop_software_last_call'] ?? null)) {
            return ['text' => 'Never', 'color' => 'warning',
                'help' => 'The billing software has not called the agent yet. Its sync must run on the shop PC and call '.self::AGENT_URL.'.'];
        }
        $at = Carbon::parse($at);
        if ($at->lt(now()->subDay())) {
            return ['text' => $at->diffForHumans(), 'color' => 'warning',
                'help' => 'No call for over a day. Check that the billing software\'s sync is running on the shop PC.'];
        }

        return ['text' => $at->diffForHumans(), 'color' => 'success', 'help' => null];
    }

    public static function windows(string $arch): string
    {
        return (str_starts_with($arch, '386') ? '32-bit' : '64-bit').(str_ends_with($arch, '-win7') ? ' Windows 7 / 8.1' : ' Windows 10 / 11');
    }

    /**
     * Where the client's agent stands, for the client page:
     * not set up, waiting for its first sync, syncing, a problem, not seen lately, or revoked.
     *
     * @return array{state: string, label: string, color: string, agent: ?SyncAgent}
     */
    public function status(Client $client): array
    {
        $agent = $client->relationLoaded('syncAgent')
            ? $client->syncAgent
            : SyncAgent::query()->where('client_id', $client->id)->first();
        $active = $this->activeTokens($client) > 0;
        $seen = $agent?->last_seen_at;

        [$state, $label, $color] = match (true) {
            ! $active && ! $seen => ['none', 'Not set up', 'gray'],
            ! $active => ['revoked', 'Access revoked', 'gray'],
            ! $seen => ['waiting', 'Waiting for the agent', 'info'],
            ($agent->last_report['ok'] ?? false) !== true => ['problem', 'Problem', 'danger'],
            // It syncs every 5 minutes: three missed cycles is worth a look.
            $seen->lt(now()->subMinutes(15)) => ['quiet', 'Not seen lately', 'warning'],
            default => ['ok', 'Syncing', 'success'],
        };

        return ['state' => $state, 'label' => $label, 'color' => $color, 'agent' => $agent];
    }

    private function baseUrl(?string $baseUrl): string
    {
        return rtrim((string) ($baseUrl ?: config('app.url')), '/');
    }
}
