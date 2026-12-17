<?php

namespace App\Filament\Concerns;

use App\Models\Client;
use App\Models\SyncAgent;
use App\Sync\SyncAccess;
use Filament\Actions\Action;
use Filament\Forms\Components\TextInput;
use Filament\Notifications\Notification;
use RuntimeException;

/**
 * The buttons that connect a client's shop PC (docs/SYNC.md): a setup code for the agent, the
 * agent program itself, and revoking its access. Used by the client's page in the admin panel
 * and by Settings → Shop software sync in the client's own panel. Each is in the activity log
 * (SyncAccess).
 */
trait ManagesSyncAgent
{
    /** The client whose agent these buttons manage. */
    abstract protected function syncClient(): Client;

    /** May the signed-in account manage it? */
    abstract protected function canManageSync(): bool;

    /** For the status section's download box (SyncStatus): shown only to who may use it. */
    public function mayManageSync(): bool
    {
        return $this->canManageSync();
    }

    /**
     * The header buttons. The downloads are not among them: they are in the status section's
     * download box, with this computer's build highlighted.
     *
     * @return list<Action>
     */
    protected function syncAgentActions(): array
    {
        return [$this->setupCodeAction(), $this->allowedProgramsAction(), $this->revokeSyncAction()];
    }

    /** A new setup code for the shop PC's agent, shown once in showSetupCode. */
    protected function setupCodeAction(): Action
    {
        return Action::make('syncSetupCode')
            ->label('Create agent setup code')
            ->icon('heroicon-o-key')
            ->authorize(fn () => $this->canManageSync())
            ->requiresConfirmation()
            ->modalIcon('heroicon-o-key')
            ->modalHeading(fn () => 'Create a setup code for '.$this->syncClient()->name.'?')
            ->modalDescription('It is pasted into the sync agent when it is installed on the shop PC. It works like a password and is shown only once. Once the agent installed with it syncs, codes made before it stop working by themselves.')
            ->modalSubmitActionLabel('Create code')
            ->action(function () {
                try {
                    $code = app(SyncAccess::class)->issueSetupCode($this->syncClient());
                } catch (RuntimeException $problem) {
                    Notification::make()->danger()->title('No setup code was made')->body($problem->getMessage())->send();

                    return;
                }

                $this->replaceMountedAction('showSetupCode', ['code' => $code]);
            });
    }

    public function showSetupCodeAction(): Action
    {
        return Action::make('showSetupCode')
            ->modalHeading(fn () => 'Setup code for '.$this->syncClient()->name)
            ->modalIcon('heroicon-o-key')
            ->modalContent(fn (array $arguments) => view('filament.clients.sync-setup-code', ['code' => $arguments['code'] ?? '']))
            ->modalSubmitAction(false)
            ->modalCancelActionLabel('Done');
    }

    // The download box (SyncStatus) mounts these by name: the installer for each Windows version.
    public function downloadAgentamd64Action(): Action
    {
        return $this->downloadAgentAction('amd64');
    }

    public function downloadAgent386Action(): Action
    {
        return $this->downloadAgentAction('386');
    }

    // Windows 7 and 8.1: builds made with Go 1.20 (AgentPackage::ARCHITECTURES).
    public function downloadAgentamd64win7Action(): Action
    {
        return $this->downloadAgentAction('amd64-win7');
    }

    public function downloadAgent386win7Action(): Action
    {
        return $this->downloadAgentAction('386-win7');
    }

    protected function downloadAgentAction(string $arch): Action
    {
        return Action::make('downloadAgent'.str_replace('-', '', $arch))
            ->label('Download installer ('.SyncAccess::windows($arch).')')
            ->icon('heroicon-o-arrow-down-tray')
            ->authorize(fn () => $this->canManageSync())
            ->action(function () use ($arch) {
                try {
                    $path = app(SyncAccess::class)->agentDownload($this->syncClient(), $arch);
                } catch (RuntimeException $problem) {
                    Notification::make()->danger()->title('The installer can\'t be downloaded')->body($problem->getMessage())->send();

                    return null;
                }

                return response()->download($path, basename($path));
            });
    }

    /** Which programs on the shop PC may call the agent: the billing software's .exe, or any. */
    protected function allowedProgramsAction(): Action
    {
        return Action::make('allowedPrograms')
            ->label('Allowed program')
            ->icon('heroicon-o-shield-check')
            ->color('gray')
            ->authorize(fn () => $this->canManageSync())
            ->modalHeading('Which program may call the agent?')
            ->modalDescription('Only the program named here may send data to the agent on the shop PC or get web orders from it; any other program there is refused. Give the billing software\'s .exe file, e.g. MSACCESS.EXE for MS Access. Leave it empty to let any program on that PC call. The agent picks this up at its next sync (within 5 minutes), and needs agent 1.4.8 or later.')
            ->fillForm(fn () => ['programs' => implode(', ', SyncAgent::query()->where('client_id', $this->syncClient()->id)->value('allowed_programs') ?? [])])
            ->schema([
                TextInput::make('programs')->label('Program (.exe)')
                    ->placeholder('MSACCESS.EXE')
                    ->helperText(fn () => ($refused = (SyncAgent::query()->where('client_id', $this->syncClient()->id)->first()?->last_report ?? [])['refused_caller'] ?? null)
                        ? 'The agent last refused '.$refused.'. If that is the billing software, add it here.'
                        : 'Several programs: separate them with commas.')
                    ->maxLength(500),
            ])
            ->modalSubmitActionLabel('Save')
            ->action(function (array $data) {
                $programs = preg_split('/\s*,\s*/', trim((string) ($data['programs'] ?? '')), -1, PREG_SPLIT_NO_EMPTY);
                try {
                    app(SyncAccess::class)->setAllowedPrograms($this->syncClient(), $programs);
                } catch (RuntimeException $problem) {
                    Notification::make()->danger()->title('Not saved')->body($problem->getMessage())->send();

                    return;
                }
                Notification::make()->success()->title('Saved')
                    ->body($programs ? 'Only '.implode(', ', $programs).' may call the agent, from its next sync.' : 'Any program on the shop PC may call the agent.')->send();
            });
    }

    protected function revokeSyncAction(): Action
    {
        return Action::make('revokeSync')
            ->label('Disconnect shop PC')
            ->icon('heroicon-o-no-symbol')
            ->color('danger')
            ->authorize(fn () => $this->canManageSync())
            ->visible(fn () => app(SyncAccess::class)->activeTokens($this->syncClient()) > 0)
            ->requiresConfirmation()
            ->modalHeading(fn () => 'Disconnect the shop PC from '.$this->syncClient()->name.'?')
            ->modalDescription('The agent on the shop PC stops syncing at once, and every setup code made so far stops working. Use this if the PC was replaced, lost or sold, or a code reached the wrong person. Other stores are not affected. To connect the shop again, create a new setup code and run the agent\'s setup with it.')
            ->modalSubmitActionLabel('Disconnect')
            ->action(function () {
                app(SyncAccess::class)->revoke($this->syncClient());
                Notification::make()->success()->title('Shop PC disconnected')
                    ->body('The agent can no longer sync, and no earlier setup code works.')->send();
            });
    }
}
