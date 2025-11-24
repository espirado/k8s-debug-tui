#!/bin/bash
echo "🌊 Starting continuous traffic generation..."
echo "Press Ctrl+C to stop"
echo ""

# Get pod IPs
NGINX_IP=$(kubectl get pod nginx -o jsonpath='{.status.podIP}')
REDIS_IP=$(kubectl get pod redis -o jsonpath='{.status.podIP}')

echo "📍 Target IPs:"
echo "  nginx: $NGINX_IP"
echo "  redis: $REDIS_IP"
echo ""
echo "🔄 Generating traffic every 2 seconds..."
echo "   - HTTP requests to nginx"
echo "   - TCP connections to redis"
echo "   - ICMP pings"
echo ""

counter=1
while true; do
    echo -ne "\r🚀 Requests sent: $counter   "
    
    # HTTP to nginx (in background)
    kubectl exec busybox -- wget -qO- http://$NGINX_IP:80 > /dev/null 2>&1 &
    
    # TCP to redis (in background)
    kubectl exec busybox -- nc -zv $REDIS_IP 6379 > /dev/null 2>&1 &
    
    # ICMP ping
    kubectl exec busybox -- ping -c 1 $NGINX_IP > /dev/null 2>&1 &
    
    # Every 5th iteration, also ping redis
    if [ $((counter % 5)) -eq 0 ]; then
        kubectl exec busybox -- ping -c 1 $REDIS_IP > /dev/null 2>&1 &
    fi
    
    counter=$((counter + 1))
    sleep 2
done
