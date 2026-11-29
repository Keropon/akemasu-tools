// DumpFunc.java - disassemble whole functions given as hex addresses.
// Usage: analyzeHeadless ... -postScript DumpFunc.java <outfile> <0xADDR>...
import ghidra.app.script.GhidraScript;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.*;
import java.io.PrintWriter;

public class DumpFunc extends GhidraScript {
    public void run() throws Exception {
        String[] args = getScriptArgs();
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        Listing listing = currentProgram.getListing();
        for (int k = 1; k < args.length; k++) {
            Address a = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(args[k]);
            Function f = currentProgram.getFunctionManager().getFunctionContaining(a);
            if (f == null) { w.println("/* no function at " + a + " */"); continue; }
            w.println("/* ===== " + f.getName() + " @ " + f.getEntryPoint() + " size=" + f.getBody().getNumAddresses() + " ===== */");
            Address addr = f.getEntryPoint();
            Address end = f.getBody().getMaxAddress();
            while (addr != null && addr.compareTo(end) <= 0) {
                Instruction ins = listing.getInstructionAt(addr);
                if (ins != null) {
                    w.println(addr + "  " + ins.toString());
                    addr = addr.add(ins.getLength());
                } else {
                    w.println(addr + "  ??");
                    addr = addr.add(1);
                }
            }
            w.println();
        }
        w.close();
        println("WROTE " + args[0]);
    }
}