package org.kidstracker.client

import android.content.Context
import org.json.JSONArray
import org.json.JSONObject

data class StoredBoost(
    val zoneId: String,
    val direction: String,
    val priority: Int,
    val locationIntervalSeconds: Int,
    val syncIntervalSeconds: Int,
    val untilMillis: Long,
    val startedAtMillis: Long,
) {
    fun toActiveBoost() = ActiveBoost(
        zoneId = zoneId,
        priority = priority,
        locationIntervalSeconds = locationIntervalSeconds,
        syncIntervalSeconds = syncIntervalSeconds,
        until = java.time.Instant.ofEpochMilli(untilMillis),
    )
}

object BoostPlanner {
    fun boostFor(zone: TrackerZone, direction: String): ZoneBoost? {
        val boost = when (direction) {
            ZoneGeofence.EVENT_ENTER -> zone.onEnter
            ZoneGeofence.EVENT_EXIT -> zone.onExit
            else -> return null
        }
        return boost.takeIf { it.enabled }
    }

    fun shouldStart(lastStartedMillis: Long?, cooldownSeconds: Int, nowMillis: Long): Boolean =
        lastStartedMillis == null || nowMillis - lastStartedMillis >= cooldownSeconds.toLong() * 1000L

    fun untilMillis(nowMillis: Long, boost: ZoneBoost): Long =
        nowMillis + boost.seconds.toLong() * 1000L

    fun active(boosts: List<StoredBoost>, nowMillis: Long): List<StoredBoost> =
        boosts.filter { it.untilMillis > nowMillis }
}

object BoostStore {
    private const val PREF_BOOSTS = "policy_boosts"
    private const val PREF_LAST_STARTED = "policy_boost_last_started"

    private fun preferences(context: Context) =
        context.getSharedPreferences(TrackerService.PREFERENCES, Context.MODE_PRIVATE)

    fun load(context: Context): List<StoredBoost> = try {
        val raw = preferences(context).getString(PREF_BOOSTS, null) ?: return emptyList()
        val array = JSONArray(raw)
        val boosts = mutableListOf<StoredBoost>()
        for (index in 0 until array.length()) {
            val item = array.optJSONObject(index) ?: continue
            val zoneId = item.optString("zone_id").trim()
            if (zoneId.isEmpty()) continue
            boosts.add(
                StoredBoost(
                    zoneId = zoneId,
                    direction = item.optString("direction", ZoneGeofence.EVENT_ENTER),
                    priority = item.optInt("priority", 0),
                    locationIntervalSeconds = item.optInt("location_interval_seconds", 10).coerceIn(1, 86400),
                    syncIntervalSeconds = item.optInt("sync_interval_seconds", 30).coerceIn(1, 86400),
                    untilMillis = item.optLong("until_millis", 0L),
                    startedAtMillis = item.optLong("started_at_millis", 0L),
                )
            )
        }
        boosts
    } catch (_: Exception) {
        emptyList()
    }

    fun save(context: Context, boosts: List<StoredBoost>) {
        val array = JSONArray()
        boosts.forEach { boost ->
            array.put(
                JSONObject()
                    .put("zone_id", boost.zoneId)
                    .put("direction", boost.direction)
                    .put("priority", boost.priority)
                    .put("location_interval_seconds", boost.locationIntervalSeconds)
                    .put("sync_interval_seconds", boost.syncIntervalSeconds)
                    .put("until_millis", boost.untilMillis)
                    .put("started_at_millis", boost.startedAtMillis)
            )
        }
        preferences(context).edit().putString(PREF_BOOSTS, array.toString()).apply()
    }

    fun active(context: Context, nowMillis: Long): List<StoredBoost> {
        val all = load(context)
        val active = BoostPlanner.active(all, nowMillis)
        if (active.size != all.size) save(context, active)
        return active
    }

    fun shouldStart(context: Context, zone: TrackerZone, direction: String, nowMillis: Long): Boolean {
        if (BoostPlanner.boostFor(zone, direction) == null) return false
        val last = lastStarted(context).optLong("${zone.id}|$direction", 0L).takeIf { it > 0L }
        return BoostPlanner.shouldStart(last, zone.cooldownSeconds, nowMillis)
    }

    fun start(context: Context, zone: TrackerZone, direction: String, nowMillis: Long): StoredBoost? {
        val boost = BoostPlanner.boostFor(zone, direction) ?: return null
        if (!shouldStart(context, zone, direction, nowMillis)) return null
        val stored = StoredBoost(
            zoneId = zone.id,
            direction = direction,
            priority = zone.priority,
            locationIntervalSeconds = boost.locationIntervalSeconds,
            syncIntervalSeconds = boost.syncIntervalSeconds,
            untilMillis = BoostPlanner.untilMillis(nowMillis, boost),
            startedAtMillis = nowMillis,
        )
        val remaining = load(context).filterNot {
            it.zoneId == zone.id && it.direction == direction && it.untilMillis > nowMillis
        }
        save(context, remaining + stored)
        val lastStarted = lastStarted(context).put("${zone.id}|$direction", nowMillis)
        preferences(context).edit().putString(PREF_LAST_STARTED, lastStarted.toString()).apply()
        return stored
    }

    private fun lastStarted(context: Context): JSONObject = try {
        JSONObject(preferences(context).getString(PREF_LAST_STARTED, "{}") ?: "{}")
    } catch (_: Exception) {
        JSONObject()
    }
}
