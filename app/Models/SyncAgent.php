<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;

/**
 * A client's installed agent: the version it runs and what its last cycle reported.
 */
class SyncAgent extends Model
{
    protected $guarded = [];

    protected $casts = [
        'allowed_programs' => 'array',
        'last_report' => 'array',
        'last_seen_at' => 'datetime',
    ];

    public function client(): BelongsTo
    {
        return $this->belongsTo(Client::class);
    }

    public static function forClient(Client $client): self
    {
        return static::firstOrCreate(['client_id' => $client->id]);
    }
}
