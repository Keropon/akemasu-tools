// DumpInsn.java - print instruction stream starting at addr.
// Usage: analyzeHeadless ... -postScript DumpInsn.java <addr> <count> <outfile>
import ghidra.app.script.GhidraScript;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.*;
import java.io.PrintWriter;

public class DumpInsn extends GhidraScript {
    public void run() throws Exception {
        String[] args = getScriptArgs();
        Address a = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(Long.decode(args[0]));
        int count = Integer.decode(args[1]);
        PrintWriter w = new PrintWriter(args[2], "UTF-8");
        Listing l = currentProgram.getListing();
        Instruction ins = l.getInstructionAt(a);
        if (ins == null) {
            w.println("// no instruction at " + a + " — trying to disassemble");
            disassemble(a);
            ins = l.getInstructionAt(a);
        }
        int n = 0;
        while (ins != null && n < count && !monitor.isCancelled()) {
            w.println(ins.getAddress() + "  " + ins.toString());
            ins = ins.getNext();
            n++;
        }
        w.close();
        println("WROTE " + args[2] + " (" + n + " insns)");
    }
}