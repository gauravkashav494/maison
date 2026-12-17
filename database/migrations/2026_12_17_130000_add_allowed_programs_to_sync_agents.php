<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * The programs on the shop PC that may call the agent (docs/SYNC.md): set in the panel, sent to the
 * agent with the answer to each report. Null or empty: any program on that PC.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('sync_agents', function (Blueprint $table) {
            $table->json('allowed_programs')->nullable()->after('client_id');
        });
    }

    public function down(): void
    {
        Schema::table('sync_agents', function (Blueprint $table) {
            $table->dropColumn('allowed_programs');
        });
    }
};
