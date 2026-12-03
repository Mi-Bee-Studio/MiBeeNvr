import { describe, it, expect } from 'vitest';
import { normalizeOnvifEndpoint } from './onvif-endpoint';

describe('normalizeOnvifEndpoint', () => {
  it.each([
    ['', ''],
    ['   ', ''],
    ['http://192.0.2.5/onvif/device_service', 'http://192.0.2.5/onvif/device_service'],
    ['http://192.0.2.5:80/onvif/device_service', 'http://192.0.2.5/onvif/device_service'],
    ['https://192.0.2.5:443/onvif/device_service', 'https://192.0.2.5/onvif/device_service'],
    ['http://192.0.2.5:8080/onvif/device_service', 'http://192.0.2.5:8080/onvif/device_service'],
    ['HTTP://Cam.Local/ONVIF/Device_Service', 'http://cam.local/ONVIF/Device_Service'],
    ['http://192.0.2.5:80/onvif/device_service/', 'http://192.0.2.5/onvif/device_service'],
    ['  http://192.0.2.5/onvif/device_service\n', 'http://192.0.2.5/onvif/device_service'],
    ['http://[2001:db8::5]:80/onvif/device_service', 'http://[2001:db8::5]/onvif/device_service'],
    ['http://192.0.2.5:80/onvif/device_service?ttl=3600', 'http://192.0.2.5/onvif/device_service'],
    ['192.0.2.5/onvif/device_service/', '192.0.2.5/onvif/device_service'],
  ])('normalizes %j to %j', (raw, want) => {
    expect(normalizeOnvifEndpoint(raw)).toBe(want);
  });

  it('tells the two spellings of one device apart from another port', () => {
    const device = normalizeOnvifEndpoint('http://192.0.2.5:80/onvif/device_service');
    expect(device).toBe(normalizeOnvifEndpoint('http://192.0.2.5/onvif/device_service'));
    expect(device).not.toBe(normalizeOnvifEndpoint('http://192.0.2.5:8080/onvif/device_service'));
  });
});
