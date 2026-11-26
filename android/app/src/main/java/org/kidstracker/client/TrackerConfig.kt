package org.kidstracker.client

import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant
import java.util.Locale

data class Schedule(
    val id: String,
    val name: String,
    val enabled: Boolean,
    val days: Set<Int>,
    val startMinute: Int,
    val endMinute: Int,
    val priority: Int,
    val locationIntervalSeconds: Int,
    val syncIntervalSeconds: Int,
)

data class SafetyCap(
    val enabled: Boolean,
    val locationIntervalSeconds: Int,
    val syncIntervalSeconds: Int,
)

data class ManualOverride(
    val locationIntervalSeconds: Int,
    val syncIntervalSeconds: Int,
    val overrideUntil: Instant,
)

data class TrackerConfig(
    val enabled: Boolean = true,
    val locationIntervalSeconds: Int = 900,
    val syncIntervalSeconds: Int = 900,
    val sleepDurationSeconds: Int = 3600,
    val gpsTimeoutSeconds: Int = 60,
    val minDistanceMeters: Float = 0f,
    val version: Long = 1,
    val schedules: List<Schedule> = emptyList(),
    val safetyCap: SafetyCap? = null,
    val manualOverride: ManualOverride? = null,
    val policyCapabilities: List<String> = emptyList(),
)

fun parseTrackerConfig(json: JSONObject): TrackerConfig {
    val schedules = mutableListOf<Schedule>()
    val scheduleArray = json.optJSONArray("schedules") ?: JSONArray()
    for (index in 0 until scheduleArray.length()) {
        val item = scheduleArray.optJSONObject(index) ?: continue
        val id = item.optString("id").trim()
        if (id.isEmpty()) continue
        val start = parseClockMinutes(item.optString("start")) ?: continue
        val end = parseClockMinutes(item.optString("end")) ?: continue
        if (start == end) continue
        val days = mutableSetOf<Int>()
        val dayArray = item.optJSONArray("days") ?: JSONArray()
        for (dayIndex in 0 until dayArray.length()) {
            val day = dayArray.optInt(dayIndex, -1)
            if (day in 1..7) days.add(day)
        }
        if (days.isEmpty()) continue
        schedules.add(
            Schedule(
                id = id,
                name = item.optString("name", id),
                enabled = item.optBoolean("enabled", true),
                days = days,
                startMinute = start,
                endMinute = end,
                priority = item.optInt("priority", 10).coerceIn(0, 1000),
                locationIntervalSeconds = item.optInt("location_interval_seconds", 60).coerceIn(1, 86400),
                syncIntervalSeconds = item.optInt("sync_interval_seconds", 60).coerceIn(1, 86400),
            )
        )
    }

    val safetyCap = json.optJSONObject("safety_cap")?.let { item ->
        SafetyCap(
            enabled = item.optBoolean("enabled", true),
            locationIntervalSeconds = item.optInt("location_interval_seconds", 30).coerceIn(1, 86400),
            syncIntervalSeconds = item.optInt("sync_interval_seconds", 60).coerceIn(1, 86400),
        )
    }

    val manualOverride = json.optJSONObject("manual_override")?.let { item ->
        val until = runCatching { Instant.parse(item.optString("override_until")) }.getOrNull()
        if (until == null) {
            null
        } else {
            ManualOverride(
                locationIntervalSeconds = item.optInt("location_interval_seconds", 60).coerceIn(1, 86400),
                syncIntervalSeconds = item.optInt("sync_interval_seconds", 60).coerceIn(1, 86400),
                overrideUntil = until,
            )
        }
    }

    val capabilities = mutableListOf<String>()
    val capabilityArray = json.optJSONArray("policy_capabilities") ?: JSONArray()
    for (index in 0 until capabilityArray.length()) {
        val value = capabilityArray.optString(index).trim()
        if (value.isNotEmpty()) capabilities.add(value)
    }

    return TrackerConfig(
        enabled = json.optBoolean("enabled", true),
        locationIntervalSeconds = json.optInt("location_interval_seconds", 900).coerceIn(5, 86400),
        syncIntervalSeconds = json.optInt("sync_interval_seconds", 900).coerceIn(5, 86400),
        sleepDurationSeconds = json.optInt("sleep_duration_seconds", 3600).coerceIn(10, 604800),
        gpsTimeoutSeconds = json.optInt("gps_timeout_seconds", 60).coerceIn(5, 180),
        minDistanceMeters = json.optDouble("min_distance_meters", 0.0).toFloat().coerceAtLeast(0f),
        version = json.optLong("version", 1),
        schedules = schedules,
        safetyCap = safetyCap,
        manualOverride = manualOverride,
        policyCapabilities = capabilities,
    )
}

fun TrackerConfig.toJson(): JSONObject {
    val scheduleArray = JSONArray()
    schedules.forEach { schedule ->
        scheduleArray.put(
            JSONObject()
                .put("id", schedule.id)
                .put("name", schedule.name)
                .put("enabled", schedule.enabled)
                .put("days", JSONArray(schedule.days.sorted()))
                .put("start", formatClockMinutes(schedule.startMinute))
                .put("end", formatClockMinutes(schedule.endMinute))
                .put("priority", schedule.priority)
                .put("location_interval_seconds", schedule.locationIntervalSeconds)
                .put("sync_interval_seconds", schedule.syncIntervalSeconds)
        )
    }

    return JSONObject()
        .put("enabled", enabled)
        .put("location_interval_seconds", locationIntervalSeconds)
        .put("sync_interval_seconds", syncIntervalSeconds)
        .put("sleep_duration_seconds", sleepDurationSeconds)
        .put("gps_timeout_seconds", gpsTimeoutSeconds)
        .put("min_distance_meters", minDistanceMeters.toDouble())
        .put("version", version)
        .put("schedules", scheduleArray)
        .apply {
            safetyCap?.let {
                put(
                    "safety_cap",
                    JSONObject()
                        .put("enabled", it.enabled)
                        .put("location_interval_seconds", it.locationIntervalSeconds)
                        .put("sync_interval_seconds", it.syncIntervalSeconds)
                )
            }
            manualOverride?.let {
                put(
                    "manual_override",
                    JSONObject()
                        .put("location_interval_seconds", it.locationIntervalSeconds)
                        .put("sync_interval_seconds", it.syncIntervalSeconds)
                        .put("override_until", it.overrideUntil.toString())
                )
            }
            if (policyCapabilities.isNotEmpty()) {
                put("policy_capabilities", JSONArray(policyCapabilities))
            }
        }
}

private fun parseClockMinutes(value: String): Int? {
    val parts = value.trim().split(':')
    if (parts.size != 2) return null
    val hour = parts[0].toIntOrNull() ?: return null
    val minute = parts[1].toIntOrNull() ?: return null
    if (hour !in 0..23 || minute !in 0..59) return null
    return hour * 60 + minute
}

private fun formatClockMinutes(totalMinutes: Int): String {
    val normalized = totalMinutes.coerceIn(0, 24 * 60 - 1)
    return String.format(Locale.ROOT, "%02d:%02d", normalized / 60, normalized % 60)
}

object CyclePolicy {
    fun effectiveIntervalSeconds(intervalSeconds: Int, batteryPercent: Int, charging: Boolean): Int {
        val multiplier = when {
            charging || batteryPercent !in 0..100 -> 1
            batteryPercent <= 15 -> 4
            batteryPercent <= 30 -> 2
            else -> 1
        }
        val interval = (intervalSeconds.coerceIn(5, 86400).toLong() * multiplier)
            .coerceAtMost(86400L).toInt()
        return if (!charging && batteryPercent in 0..5) maxOf(interval, 3600) else interval
    }

    fun shouldRecord(distanceMeters: Float, minimumDistanceMeters: Float): Boolean =
        minimumDistanceMeters <= 0f || distanceMeters >= minimumDistanceMeters
}
