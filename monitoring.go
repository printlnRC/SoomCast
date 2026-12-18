// Remote CPU, memory, and root filesystem metric collection for SoomCast.
package main

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

const monitoringCommand = `export LC_ALL=C
awk '/^cpu / { total=0; for (i=2; i<=NF; i++) total+=$i; idle=$5+$6; printf "CPU %d %d\n", total, idle; exit }' /proc/stat
sleep 1
awk '/^cpu / { total=0; for (i=2; i<=NF; i++) total+=$i; idle=$5+$6; printf "CPU %d %d\n", total, idle; exit }' /proc/stat
awk '/^MemTotal:/ { total=$2 } /^MemAvailable:/ { available=$2; found=1 } END { if (total > 0 && found && available <= total) printf "MEM %.2f %d %d\n", (total-available)*100/total, total-available, total; else exit 1 }' /proc/meminfo
df -Pk / | awk 'NR == 2 { gsub(/%/, "", $5); printf "DISK %s %s %s\n", $5, $3, $2 }'`

const dockerMonitoringCommand = `if command -v docker >/dev/null 2>&1; then
  if containers=$(docker ps -aq 2>/dev/null) && running=$(docker ps -q 2>/dev/null); then
    total=$(printf '%s\n' "$containers" | awk 'NF { count++ } END { print count+0 }')
    active=$(printf '%s\n' "$running" | awk 'NF { count++ } END { print count+0 }')
    printf "DOCKER %s %s\n" "$total" "$active"
  else
    printf "DOCKER_ERROR\n"
  fi
else
  printf "DOCKER_UNAVAILABLE\n"
fi`

func monitoringCommandForDocker(enabled bool) string {
	if !enabled {
		return monitoringCommand
	}
	return monitoringCommand + "\n" + dockerMonitoringCommand
}

const monitoringCommandTimeout = 12 * time.Second

func collectMetricsOnTargets(
	ctx context.Context,
	targets []Target,
	dockerEnabledTargets map[uint64]bool,
) []ServerMetrics {
	var wg sync.WaitGroup
	resultsCh := make(chan ServerMetrics, len(targets))

	for _, target := range targets {
		wg.Add(1)
		go func(target Target) {
			defer wg.Done()
			result := ServerMetrics{
				TargetID:   target.ID,
				TargetName: target.Name,
				Addr:       target.Addr,
			}
			stdout, stderr, exitCode, err := runSSHCommand(
				ctx,
				target,
				monitoringCommandForDocker(dockerEnabledTargets[target.ID]),
				false,
			)
			if err != nil {
				result.Err = fmt.Errorf("collecte des métriques: %w: %s", err, displayOutput(stderr))
			} else if exitCode != 0 {
				result.Err = fmt.Errorf("collecte des métriques : code %d: %s", exitCode, displayOutput(stderr))
			} else {
				result, err = parseServerMetrics(stdout)
				if err != nil {
					result.Err = err
				}
				result.TargetID = target.ID
				result.TargetName = target.Name
				result.Addr = target.Addr
			}
			result.CollectedAt = time.Now()
			resultsCh <- result
		}(target)
	}

	go func() {
		wg.Wait()
		close(resultsCh)
	}()

	results := make([]ServerMetrics, 0, len(targets))
	for result := range resultsCh {
		results = append(results, result)
	}
	return results
}

func parseServerMetrics(output string) (ServerMetrics, error) {
	var (
		cpuTotal  [2]uint64
		cpuIdle   [2]uint64
		cpuCount  int
		metrics   ServerMetrics
		gotMemory bool
		gotDisk   bool
		gotDocker bool
	)

	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "CPU":
			if len(fields) != 3 || cpuCount >= len(cpuTotal) {
				return ServerMetrics{}, fmt.Errorf("sortie CPU invalide %q", line)
			}
			total, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return ServerMetrics{}, fmt.Errorf("total CPU invalide %q: %w", fields[1], err)
			}
			idle, err := strconv.ParseUint(fields[2], 10, 64)
			if err != nil {
				return ServerMetrics{}, fmt.Errorf("temps d'inactivité CPU invalide %q: %w", fields[2], err)
			}
			cpuTotal[cpuCount] = total
			cpuIdle[cpuCount] = idle
			cpuCount++
		case "MEM":
			if gotMemory {
				return ServerMetrics{}, fmt.Errorf("mesure mémoire dupliquée")
			}
			if len(fields) != 4 {
				return ServerMetrics{}, fmt.Errorf("sortie mémoire invalide %q", line)
			}
			percent, err := parsePercent(fields[1])
			if err != nil {
				return ServerMetrics{}, fmt.Errorf("pourcentage mémoire invalide: %w", err)
			}
			used, err := strconv.ParseUint(fields[2], 10, 64)
			if err != nil {
				return ServerMetrics{}, fmt.Errorf("mémoire utilisée invalide: %w", err)
			}
			total, err := strconv.ParseUint(fields[3], 10, 64)
			if err != nil || total == 0 || used > total {
				return ServerMetrics{}, fmt.Errorf("mémoire totale invalide %q", fields[3])
			}
			metrics.MemoryPercent = percent
			metrics.MemoryUsedKB = used
			metrics.MemoryTotalKB = total
			gotMemory = true
		case "DISK":
			if gotDisk {
				return ServerMetrics{}, fmt.Errorf("mesure disque dupliquée")
			}
			if len(fields) != 4 {
				return ServerMetrics{}, fmt.Errorf("sortie disque invalide %q", line)
			}
			percent, err := parsePercent(fields[1])
			if err != nil {
				return ServerMetrics{}, fmt.Errorf("pourcentage disque invalide: %w", err)
			}
			used, err := strconv.ParseUint(fields[2], 10, 64)
			if err != nil {
				return ServerMetrics{}, fmt.Errorf("espace disque utilisé invalide: %w", err)
			}
			total, err := strconv.ParseUint(fields[3], 10, 64)
			if err != nil || total == 0 || used > total {
				return ServerMetrics{}, fmt.Errorf("espace disque total invalide %q", fields[3])
			}
			metrics.DiskPercent = percent
			metrics.DiskUsedKB = used
			metrics.DiskTotalKB = total
			gotDisk = true
		case "DOCKER":
			if gotDocker {
				return ServerMetrics{}, fmt.Errorf("mesure Docker dupliquée")
			}
			if len(fields) != 3 {
				return ServerMetrics{}, fmt.Errorf("sortie Docker invalide %q", line)
			}
			total, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return ServerMetrics{}, fmt.Errorf("nombre total de conteneurs Docker invalide: %w", err)
			}
			running, err := strconv.ParseUint(fields[2], 10, 64)
			if err != nil || running > total {
				return ServerMetrics{}, fmt.Errorf("nombre de conteneurs Docker en cours invalide %q", fields[2])
			}
			metrics.DockerTotal = total
			metrics.DockerRunning = running
			metrics.DockerCollected = true
			gotDocker = true
		case "DOCKER_UNAVAILABLE":
			if gotDocker || len(fields) != 1 {
				return ServerMetrics{}, fmt.Errorf("sortie Docker indisponible invalide %q", line)
			}
			metrics.DockerErr = fmt.Errorf("Docker n'est pas installé")
			metrics.DockerCollected = true
			gotDocker = true
		case "DOCKER_ERROR":
			if gotDocker || len(fields) != 1 {
				return ServerMetrics{}, fmt.Errorf("sortie d'erreur Docker invalide %q", line)
			}
			metrics.DockerErr = fmt.Errorf("Docker est inaccessible (daemon arrêté ou permissions insuffisantes)")
			metrics.DockerCollected = true
			gotDocker = true
		}
	}

	if cpuCount != len(cpuTotal) {
		return ServerMetrics{}, fmt.Errorf("la sortie contient %d mesures CPU, 2 attendues", cpuCount)
	}
	if !gotMemory {
		return ServerMetrics{}, fmt.Errorf("mesure mémoire absente")
	}
	if !gotDisk {
		return ServerMetrics{}, fmt.Errorf("mesure disque absente")
	}
	if !gotDocker {
		metrics.DockerCollected = false
	}
	totalDelta := cpuTotal[1] - cpuTotal[0]
	if cpuTotal[1] <= cpuTotal[0] || cpuIdle[1] < cpuIdle[0] || totalDelta == 0 {
		return ServerMetrics{}, fmt.Errorf("delta CPU invalide")
	}
	idleDelta := cpuIdle[1] - cpuIdle[0]
	if idleDelta > totalDelta {
		return ServerMetrics{}, fmt.Errorf("delta CPU inactif supérieur au delta total")
	}
	metrics.CPUPercent = 100 * (1 - float64(idleDelta)/float64(totalDelta))
	return metrics, nil
}

func parsePercent(value string) (float64, error) {
	if strings.Count(value, ",") == 1 && !strings.Contains(value, ".") {
		value = strings.Replace(value, ",", ".", 1)
	}
	percent, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, fmt.Errorf("%q: %w", value, err)
	}
	if math.IsNaN(percent) || math.IsInf(percent, 0) || percent < 0 || percent > 100 {
		return 0, fmt.Errorf("valeur hors limites: %.2f", percent)
	}
	return percent, nil
}
