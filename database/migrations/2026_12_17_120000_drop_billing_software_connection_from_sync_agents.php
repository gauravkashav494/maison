<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * The shop software now calls the agent on its own PC (docs/LOCAL-API.md), so the agent no longer
 * needs the billing software's API address and key.
 */
return new class extends Migration
{
    public function up(): void
    {
        if (Schema::hasColumn('sync_agents', 'local_api_url')) {
            Schema::table('sync_agents', function (Blueprint $table) {
                $table->dropColumn(['local_api_url', 'local_api_key']);
            });
        }
    }

    public function down(): void
    {
        Schema::table('sync_agents', function (Blueprint $table) {
            $table->string('local_api_url', 500)->nullable()->after('client_id');
            $table->text('local_api_key')->nullable()->after('local_api_url');
        });
    }
};
