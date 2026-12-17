<?php

namespace App\Http\Controllers\Api;

use App\Clients\ClientContext;
use App\Http\Controllers\Controller;
use App\Models\SyncAgent;
use App\Sync\AgentPackage;
use App\Sync\SyncAccess;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\Rule;
use Symfony\Component\HttpFoundation\Response;

/** Keeps an installed agent current, so it never has to be downloaded again. */
class SyncAgentController extends Controller
{
    private function agent(): SyncAgent
    {
        return SyncAgent::forClient(app(ClientContext::class)->client());
    }

    public function package(Request $request, AgentPackage $package): JsonResponse
    {
        $arch = $this->arch($request);

        if (hash_equals((string) $package->version($arch), (string) $request->query('have'))) {
            return response()->json(['current' => true]);
        }
        if (! $package->isSigned($arch)) {
            return response()->json(['message' => 'No signed agent is available.'], 503);
        }

        return response()->json([
            'current' => false,
            'version' => $package->version($arch),
            'signature' => $package->signature($arch),
        ]);
    }

    public function binary(Request $request, AgentPackage $package): Response
    {
        $arch = $this->arch($request);
        abort_unless($package->isSigned($arch), 503, 'No signed agent is available.');

        return response()->file($package->binaryPath($arch), ['Content-Type' => 'application/octet-stream']);
    }

    private function arch(Request $request): string
    {
        return $request->validate(['arch' => ['required', Rule::in(AgentPackage::ARCHITECTURES)]])['arch'];
    }

    public function report(Request $request): JsonResponse
    {
        $data = $request->validate([
            'agent_version' => ['nullable', 'string', 'max:64'],
            'ok' => ['required', 'boolean'],
            'message' => ['nullable', 'string', 'max:1000'],
            'counts' => ['nullable', 'array'],
            'errors' => ['nullable', 'array', 'max:50'],
            'errors.*' => ['string', 'max:1000'],
            // Where the shop software calls the agent on its PC, shown in the panel.
            'local_api_url' => ['nullable', 'string', 'max:100', 'regex:#^http://127\.(0\.0\.1|83\.66\.1):\d{1,5}/ecom/v1$#'],
            // The release number and build, for people; updates go by agent_version (the fingerprint).
            'agent_release' => ['nullable', 'string', 'max:20', 'regex:/^\d+\.\d+\.\d+$/'],
            'agent_build' => ['nullable', 'string', Rule::in(AgentPackage::ARCHITECTURES)],
            // When the shop software last called the agent: shows whether it really reaches it.
            'shop_software_last_call' => ['nullable', 'date'],
            // The last program the agent refused for not being the allowed one.
            'refused_caller' => ['nullable', 'string', 'max:260'],
            'refused_caller_at' => ['nullable', 'date'],
        ]);

        $agent = $this->agent();
        $agent->update([
            'agent_version' => $data['agent_version'] ?? null,
            'last_seen_at' => now(),
            'last_report' => $data,
        ]);

        // A report means this agent is installed and syncing: older setup codes are no longer needed.
        if ($token = $request->attributes->get('sync_token')) {
            app(SyncAccess::class)->retireOlderSetupCodes($token);
        }

        // The programs the store lets call the agent on the shop PC; an empty list lets any.
        return response()->json(['stored' => true, 'allowed_programs' => array_values($agent->allowed_programs ?? [])]);
    }
}
