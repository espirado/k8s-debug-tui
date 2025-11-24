#!/bin/bash

echo "🌊 Starting demo traffic generator..."

NGINX_IP=$(kubectl get pod nginx -o jsonpath='{.status.podIP}')
REDIS_IP=$(kubectl get pod redis -o jsonpath='{.status.podIP}')

echo "📍 Target IPs: nginx=$NGINX_IP redis=$REDIS_IP"
echo "🔄 Generating traffic (press Ctrl+C to stop)..."
echo ""

counter=1
while true; do
    echo -ne "\r🚀 Traffic burst #$counter   "
    
    # HTTP requests
    kubectl exec busybox -- wget -qO- http://$NGINX_IP:80 > /dev/null 2>&1 &
    
    # TCP connections
    kubectl exec busybox -- nc -zv $REDIS_IP 6379 > /dev/null 2>&1 &
    
    # ICMP pings
    kubectl exec busybox -- ping -c 1 $NGINX_IP > /dev/null 2>&1 &
    
    if [ $((counter % 3)) -eq 0 ]; then
        kubectl exec busybox -- ping -c 1 $REDIS_IP > /dev/null 2>&1 &
    fi
    
    counter=$((counter + 1))
    sleep 3
done

